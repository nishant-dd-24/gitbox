package managed

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// sql runs statements on a database file with LocalDB, as a page would,
// and returns the first value of the last one. create makes the file.
func sql(t *testing.T, file string, create bool, statements string) string {
	t.Helper()
	out, err := sqlCommand(file, create, statements, false).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func sqlCommand(file string, create bool, statements string, hold bool) *exec.Cmd {
	c := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `
$ErrorActionPreference = 'Stop'
$at = 'Data Source=(LocalDB)\MSSQLLocalDB;Integrated Security=True;Connect Timeout=60;Pooling=False'
if ($env:T_CREATE) {
  $c = New-Object System.Data.SqlClient.SqlConnection($at); $c.Open(); $m = $c.CreateCommand()
  $m.CommandText = 'CREATE DATABASE [gbtest] ON (NAME = ''School'', FILENAME = ''' + $env:T_FILE.Replace('''', '''''') + ''') LOG ON (NAME = ''School_log'', FILENAME = ''' + ($env:T_FILE.Replace('''', '''''') -replace '\.mdf$', '_log.ldf') + '''); EXEC sp_detach_db ''gbtest'''
  [void]$m.ExecuteNonQuery(); $c.Close()
}
$c = New-Object System.Data.SqlClient.SqlConnection($at + ';AttachDbFilename=' + $env:T_FILE); $c.Open(); $m = $c.CreateCommand()
$m.CommandText = $env:T_SQL; $v = $m.ExecuteScalar(); [Console]::WriteLine('' + $v)
if ($env:T_HOLD) { [void][Console]::In.ReadLine() }
$m.CommandText = 'DECLARE @n nvarchar(300) = DB_NAME(); USE master; EXEC(''ALTER DATABASE ['' + @n + ''] SET OFFLINE WITH ROLLBACK IMMEDIATE''); EXEC sp_detach_db @n'
[void]$m.ExecuteNonQuery()
$c.Close()`)
	c.Env = append(os.Environ(), "T_FILE="+file, "T_SQL="+statements)
	if create {
		c.Env = append(c.Env, "T_CREATE=1")
	}
	if hold {
		c.Env = append(c.Env, "T_HOLD=1")
	}
	return c
}

// A database goes to another PC as a copy, also while the page runs.
func TestDatabases(t *testing.T) {
	m, _ := filepath.Glob(`C:\Program Files\Microsoft SQL Server\*\Tools\Binn\SqlLocalDB.exe`)
	if len(m) == 0 {
		t.Skip("LocalDB is not installed")
	}
	// The first start in an account can take longer than a connection waits.
	if out, err := exec.Command(m[len(m)-1], "start", "MSSQLLocalDB").CombinedOutput(); err != nil {
		t.Logf("starting LocalDB: %v: %s", err, out)
	}
	o := newOnline(t)
	o.teammate("main", map[string]string{"Web/Default.aspx": "<h1>School</h1>\n", "Web/App_Data/Starter.mdf": "in the repository"})
	o.clone()
	s := o.begin(nil)
	list := func() []Database {
		t.Helper()
		all, err := o.p.Databases(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	o.write("Web/App_Data/notes.bak", "no copy of a database")
	if got := list(); len(got) != 0 {
		t.Errorf("no databases yet: %+v", got)
	}
	const name = "Web/App_Data/School's größe.mdf"
	mdf := filepath.Join(o.p.Folder, filepath.FromSlash(name))
	bak := strings.TrimSuffix(mdf, ".mdf") + ".bak"
	sql(t, mdf, true, "CREATE TABLE Pupils(name nvarchar(50)); INSERT Pupils VALUES(N'अंकिता')")
	if got := list(); len(got) != 1 || got[0].Path != name || !got[0].Here || !got[0].Copied.IsZero() {
		t.Fatalf("a database: %+v", got)
	}

	// Closed: the file itself is not touched.
	before, err := os.ReadFile(mdf)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CopyDatabase(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(mdf); string(after) != string(before) {
		t.Error("the database was changed")
	}
	if got := list(); len(got) != 1 || got[0].Copied.IsZero() || !beginsWith(bak, tape) {
		t.Errorf("after the copy: %+v", got)
	}

	// In use, with something new in it.
	c := sqlCommand(mdf, false, "INSERT Pupils VALUES(N'Ravi'); SELECT COUNT(*) FROM Pupils", true)
	in, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	c.Stderr = os.Stderr
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "2" {
		t.Fatalf("%q %v", line, err)
	}
	if _, err := os.ReadFile(mdf); err == nil {
		t.Error("the database is not in use, so this shows nothing")
	}
	if err := s.CopyDatabase(t.Context(), name); err != nil {
		t.Errorf("in use: %v", err)
	}
	var no *NoCopy
	if err := s.MakeDatabase(t.Context(), name); !errors.As(err, &no) || !strings.Contains(no.What, "is there already") {
		t.Errorf("it is written over: %v", err)
	}
	io.WriteString(in, "\n")
	if err := c.Wait(); err != nil {
		t.Error(err)
	}

	// The copy is a file like any other, and the database is not.
	st := o.must(gitop.Request{Op: gitop.OpStatus}).Status
	var files []string
	for _, f := range st.Files {
		files = append(files, f.Path)
	}
	if got := strings.Join(files, "|"); !strings.Contains(got, "größe.bak") || strings.Contains(got, ".mdf") || strings.Contains(got, ".ldf") {
		t.Errorf("Git sees %q", got)
	}

	// Another PC.
	os.Remove(mdf)
	os.Remove(strings.TrimSuffix(mdf, ".mdf") + "_log.ldf")
	if got := list(); len(got) != 1 || got[0].Here || got[0].Path != name {
		t.Fatalf("only the copy: %+v", got)
	}
	if err := s.MakeDatabase(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	if got := sql(t, mdf, false, "SELECT STRING_AGG(name, N',') FROM Pupils WHERE name = N'Ravi' OR name = N'अंकिता'"); !strings.Contains(got, "Ravi") {
		t.Errorf("the new database has %q", got)
	}

	// Something else with that name.
	o.write("Web/App_Data/Fake.mdf", "not a database")
	if err := s.CopyDatabase(t.Context(), "Web/App_Data/Fake.mdf"); !errors.As(err, &no) || no.Err == nil {
		t.Errorf("no database: %v", err)
	}
	o.write("Web/App_Data/Old.bak", "TAPE, and nothing more")
	if err := s.MakeDatabase(t.Context(), "Web/App_Data/Old.mdf"); !errors.As(err, &no) || no.Err == nil {
		t.Errorf("no copy of one: %v", err)
	}
	if _, err := os.Stat(filepath.Join(o.p.Folder, "Web", "App_Data", "Old.mdf")); err == nil {
		t.Error("a database came of it all the same")
	}
	if ents, _ := filepath.Glob(filepath.Join(o.p.Dir(), "database-*")); len(ents) != 0 {
		t.Errorf("left: %q", ents)
	}
}
