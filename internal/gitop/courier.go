package gitop

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
)

// CourierRequest is one line on the courier's standard input (D-078): a
// request for RunTransfer and the transfer repository, by name, under
// the courier's /workspace.
type CourierRequest struct {
	Dir     string          `json:"dir"`
	Request json.RawMessage `json:"request"`
}

var transferNameRE = regexp.MustCompile(`^t[0-9]{1,9}$`)

// ValidTransferName says whether name can name a transfer repository in
// a courier's area.
func ValidTransferName(name string) bool { return transferNameRE.MatchString(name) }

// MaxCourierLine bounds one request line.
const MaxCourierLine = MaxRequestBytes + 256

// ReadLine reads one newline-ended line of at most max bytes, newline
// excluded. io.EOF means a clean end before any byte of a line.
func ReadLine(r *bufio.Reader, max int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > max+1 {
			return nil, errors.New("line too long")
		}
		switch {
		case err == nil:
			return line[:len(line)-1], nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(line) == 0:
			return nil, io.EOF
		default:
			return nil, fmt.Errorf("unfinished line: %w", err)
		}
	}
}

// CourierMain is `gitbox __courier URL`, Trusted Mode's long-lived
// network sandbox: one request per line on standard input, one result
// per line on standard output, in order, until standard input ends. It
// does nothing but RunTransfer in /workspace/<dir>.
func CourierMain(args []string) int {
	if len(args) != 1 || !RemoteOK(args[0]) {
		fmt.Fprintln(os.Stderr, "gitbox __courier: the only argument is the broker's URL")
		return 125
	}
	return Courier("/workspace", args[0], os.Stdin, os.Stdout)
}

// Courier serves requests from in until it ends; see CourierMain.
func Courier(area, remote string, in io.Reader, out io.Writer) int {
	rd := bufio.NewReaderSize(in, 64<<10)
	w := bufio.NewWriter(out)
	for {
		line, err := ReadLine(rd, MaxCourierLine)
		if errors.Is(err, io.EOF) {
			return 0
		}
		if err != nil {
			return 125 // the supervisor sent something it never sends
		}
		var cr CourierRequest
		var res *Result
		if json.Unmarshal(line, &cr) != nil || !ValidTransferName(cr.Dir) {
			res = fail(ErrBadRequest, "not a courier request")
		} else {
			res = RunTransfer(area+"/"+cr.Dir, remote, bytes.NewReader(cr.Request))
		}
		if err := json.NewEncoder(w).Encode(res); err != nil {
			return 125
		}
		if err := w.Flush(); err != nil {
			return 125
		}
	}
}
