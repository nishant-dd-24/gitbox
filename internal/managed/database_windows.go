package managed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// A database in App_Data is no file like the others (D-086 u, WINDOWS.md
// §10 S9): LocalDB alone has it open while the page runs, and it is
// another one each time. So Git ignores it. The student can have a copy of
// it made, Shop.bak beside Shop.mdf, which is a file like any other: it
// is backed up, saved in checkpoints, and made into a database again on
// another PC.

// Database is one of the project's databases.
type Database struct {
	Path   string    // the .mdf, in the project, with forward slashes
	Copy   string    // the .bak beside it, there or not
	Here   bool      // the database is here; else only its copy is
	Copied time.Time // when the copy was made; zero: there is none
}

// tape begins a backup of SQL Server's.
var tape = []byte("TAPE")

// Databases lists the project's databases, but for those that are in the
// repository themselves.
func (p *Project) Databases(ctx context.Context) ([]Database, error) {
	all, err := p.walk()
	if err != nil {
		return nil, err
	}
	const most = 50
	at := map[string]*Database{} // by the path without its ending, in capitals
	var order []string
	for _, name := range all {
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".mdf" && ext != ".bak" || len(order) == most {
			continue
		}
		stem := name[:len(name)-len(ext)]
		key := winsys.UpperName(stem)
		d := at[key]
		if ext == ".bak" {
			full := filepath.Join(p.Folder, filepath.FromSlash(name))
			fi, err := os.Lstat(full)
			if err != nil || !fi.Mode().IsRegular() || !beginsWith(full, tape) {
				continue
			}
			if d == nil {
				d = &Database{Path: stem + ".mdf"}
				at[key], order = d, append(order, key)
			}
			d.Copy, d.Copied = name, fi.ModTime()
			continue
		}
		if d == nil {
			d = &Database{Copy: stem + ".bak"}
			at[key], order = d, append(order, key)
		}
		d.Path, d.Here = name, true
	}
	if len(order) == 0 {
		return nil, nil
	}
	inGit, err := p.query(ctx, "ls-files", "-z", "--", ":(glob,icase)**/*.mdf")
	if err != nil {
		return nil, err
	}
	known := strings.Split(inGit, "\x00")
	var out []Database
	for _, key := range order {
		if d := at[key]; !slices.Contains(known, d.Path) {
			out = append(out, *d)
		}
	}
	return out, nil
}

func beginsWith(name string, what []byte) bool {
	f, err := os.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, len(what))
	_, err = io.ReadFull(f, b)
	return err == nil && bytes.Equal(b, what)
}

// database is the one that name means, as it is now.
func (p *Project) database(ctx context.Context, name string) (*Database, error) {
	t, err := p.Look()
	if err != nil {
		return nil, err
	}
	if !t.None() {
		return nil, t
	}
	all, err := p.Databases(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range all {
		if d.Path == name {
			return &d, nil
		}
	}
	return nil, &NoCopy{What: name + " is no longer in the project."}
}

// NoCopy is why nothing came of a copy of a database, or of a database
// made from one (app.Explained).
type NoCopy struct {
	What, Next string
	Err        error
}

func (e *NoCopy) Error() string {
	if e.Err != nil {
		return e.What + " " + e.Err.Error()
	}
	return e.What
}
func (e *NoCopy) Unwrap() error { return e.Err }

// Plain is what happened, what it means for the user's work, and what
// they can do.
func (e *NoCopy) Plain() (what, safe, next string) {
	what = e.What
	if e.Err != nil {
		what += " (" + e.Err.Error() + ")"
	}
	return what, "The database is as it was.", e.Next
}

// alone runs do while no Git operation and no copy is under way.
func (s *Session) alone(ctx context.Context, do func() error) error {
	for !s.Runner.writing.TryLock() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer s.Runner.writing.Unlock()
	if s.Runner.over {
		return ErrEnded
	}
	return do()
}

// CopyDatabase puts a copy of the database name beside it, in the place of
// an earlier one, also while a program uses the database.
func (s *Session) CopyDatabase(ctx context.Context, name string) error {
	err := s.alone(ctx, func() error {
		p := s.Project
		d, err := p.database(ctx, name)
		if err != nil {
			return err
		}
		if !d.Here {
			return &NoCopy{What: d.Path + " is not here, only its copy is."}
		}
		if !d.Copied.IsZero() {
			// The earlier copy may be in no checkpoint.
			if _, err := s.Copies.Take(ctx, recovery.ReasonBeforeGitOp); err != nil {
				return fmt.Errorf("%w: %v", ErrNoCopy, err)
			}
		}
		tmp, err := os.MkdirTemp(p.dir, "database-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		made := filepath.Join(tmp, "copy.bak")
		from := filepath.Join(p.Folder, filepath.FromSlash(d.Path))
		if err := localDB(ctx, "copy", from, made, tmp); err != nil {
			return &NoCopy{What: "There is no new copy of " + d.Path + ".", Next: "Is it a database of Visual Studio's LocalDB? If another program has it open, close that and try again.", Err: err}
		}
		to := filepath.Join(p.Folder, filepath.FromSlash(d.Copy))
		if err := place(made, to); err != nil {
			return &NoCopy{What: "The copy could not be put into the project, at " + d.Copy + ".", Next: "Close the program that has it open, then try again.", Err: err}
		}
		return nil
	})
	if err == nil && s.Backups != nil {
		poke(s.soon)
	}
	return err
}

// place copies the file made to to, in one step for whoever looks at to.
func place(made, to string) error {
	in, err := os.Open(made)
	if err != nil {
		return err
	}
	defer in.Close()
	part := to + ".gitbox-new"
	os.Remove(part) // left by a crash
	out, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err == nil {
		err = fsafe.Replace(part, to)
	}
	if err != nil {
		os.Remove(part)
	}
	return err
}

// MakeDatabase makes the database name from its copy. It never writes over
// one that is there.
func (s *Session) MakeDatabase(ctx context.Context, name string) error {
	return s.alone(ctx, func() error {
		p := s.Project
		d, err := p.database(ctx, name)
		if err != nil {
			return err
		}
		to := filepath.Join(p.Folder, filepath.FromSlash(d.Path))
		log := strings.TrimSuffix(to, filepath.Ext(to)) + "_log.ldf"
		for _, f := range []string{to, log} {
			if _, err := os.Lstat(f); !errors.Is(err, fs.ErrNotExist) {
				return &NoCopy{What: filepath.Base(f) + " is there already.", Next: "To have the copy in its place, rename or delete it first."}
			}
		}
		from := filepath.Join(p.Folder, filepath.FromSlash(d.Copy))
		if err := localDB(ctx, "make", from, to, log); err != nil {
			os.Remove(to)
			os.Remove(log)
			return &NoCopy{What: "No database could be made from " + d.Copy + ".", Next: "A copy from a newer Visual Studio does not open in an older one.", Err: err}
		}
		return nil
	})
}

// databaseLimit bounds one step with LocalDB, which may have to be
// started first.
const databaseLimit = 3 * time.Minute

// localDB has the user's LocalDB, the one that Visual Studio's projects
// use, copy a database into a file or make one from it. Windows'
// own PowerShell and .NET Framework speak to it, so that Gitbox needs no
// database driver. LocalDB stays running for a while, as after a page, so
// it is not ended with the script.
func localDB(ctx context.Context, do, from, to, third string) error {
	ctx, stop := context.WithTimeout(ctx, databaseLimit)
	defer stop()
	c := exec.CommandContext(ctx, filepath.Join(winsys.SystemDirectory(), "WindowsPowerShell", "v1.0", "powershell.exe"),
		"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", databaseScript)
	c.Dir = winsys.SystemDirectory()
	for _, v := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(v), "PSMODULEPATH=") {
			c.Env = append(c.Env, v)
		}
	}
	c.Env = append(c.Env, "GITBOX_DO="+do, "GITBOX_FROM="+from, "GITBOX_TO="+to, "GITBOX_THIRD="+third)
	const noWindow = 0x08000000
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow}
	c.WaitDelay = 5 * time.Second
	said := &capped{n: 2000}
	c.Stdout, c.Stderr = io.Discard, said
	err := c.Run()
	if err == nil || errors.Is(err, exec.ErrWaitDelay) && c.ProcessState.Success() {
		return nil
	}
	if ctx.Err() != nil {
		return errors.New("it took too long")
	}
	if words := strings.TrimSpace(said.String()); words != "" {
		return errors.New(words)
	}
	return err
}

// databaseScript has no double quotation marks, so that it goes on a
// command line as it is; what it works on comes in the environment.
//
// A database that is attached is copied as it is in use. Another one is
// copied as a file first, because attaching changes the file.
const databaseScript = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$from = $env:GITBOX_FROM; $to = $env:GITBOX_TO; $third = $env:GITBOX_THIRD
$name = 'gitbox-' + [Guid]::NewGuid().ToString('N')
$attached = $false; $why = $null; $c = $null
try {
  $c = New-Object System.Data.SqlClient.SqlConnection('Data Source=(LocalDB)\MSSQLLocalDB;Integrated Security=True;Connect Timeout=60;Pooling=False')
  $c.Open()
  function Run($q, $p = @{}) {
    $m = $c.CreateCommand(); $m.CommandTimeout = 150; $m.CommandText = $q
    foreach ($k in $p.Keys) { [void]$m.Parameters.AddWithValue($k, $p[$k]) }
    $r = $m.ExecuteReader(); $t = New-Object System.Data.DataTable; $t.Load($r); , $t
  }
  if ($env:GITBOX_DO -eq 'copy') {
    $db = (Run 'SELECT DB_NAME(database_id) AS n FROM sys.master_files WHERE type = 0 AND physical_name = @p' @{ '@p' = $from }).Rows
    if ($db.Count -gt 0) { $use = $db[0].n } else {
      $a = Join-Path $third 'a.mdf'; $l = Join-Path $third 'a_log.ldf'
      [IO.File]::Copy($from, $a)
      $log = $from.Substring(0, $from.Length - 4) + '_log.ldf'
      if ([IO.File]::Exists($log)) {
        [IO.File]::Copy($log, $l)
        [void](Run ('CREATE DATABASE [' + $name + '] ON (FILENAME = N''' + $a.Replace('''', '''''') + '''), (FILENAME = N''' + $l.Replace('''', '''''') + ''') FOR ATTACH'))
      } else {
        [void](Run ('CREATE DATABASE [' + $name + '] ON (FILENAME = N''' + $a.Replace('''', '''''') + ''') FOR ATTACH_REBUILD_LOG'))
      }
      $attached = $true; $use = $name
    }
    [void](Run ('BACKUP DATABASE [' + $use.Replace(']', ']]') + '] TO DISK = @f WITH COPY_ONLY, INIT, FORMAT, CHECKSUM') @{ '@f' = $to })
  } else {
    $in = (Run 'RESTORE FILELISTONLY FROM DISK = @f' @{ '@f' = $from }).Rows
    $d = @($in | Where-Object { $_.Type -eq 'D' }); $g = @($in | Where-Object { $_.Type -eq 'L' })
    if ($d.Count -ne 1 -or $g.Count -ne 1) { throw 'The copy is of a database with more than one file.' }
    [void](Run ('RESTORE DATABASE [' + $name + '] FROM DISK = @f WITH CHECKSUM, MOVE @a TO @m, MOVE @b TO @n') @{ '@f' = $from; '@a' = $d[0].LogicalName; '@m' = $to; '@b' = $g[0].LogicalName; '@n' = $third })
    $attached = $true
  }
} catch {
  $why = $_.Exception.GetBaseException().Message
} finally {
  if ($attached) { try { [void](Run ('EXEC sp_detach_db N''' + $name + '''')) } catch { if (-not $why) { $why = $_.Exception.GetBaseException().Message } } }
  if ($c) { $c.Dispose() }
}
if ($why) { [Console]::Error.WriteLine($why); exit 1 }
exit 0
`
