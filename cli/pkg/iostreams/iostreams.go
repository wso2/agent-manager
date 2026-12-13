// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package iostreams

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

type IOStreams struct {
	In     io.Reader
	Out    io.Writer
	ErrOut io.Writer
	JSON   bool

	stdinIsTerminal  bool
	stdoutIsTerminal bool
	stderrIsTerminal bool
}

func System() *IOStreams {
	return &IOStreams{
		In:               os.Stdin,
		Out:              os.Stdout,
		ErrOut:           os.Stderr,
		stdinIsTerminal:  term.IsTerminal(int(os.Stdin.Fd())),
		stdoutIsTerminal: term.IsTerminal(int(os.Stdout.Fd())),
		stderrIsTerminal: term.IsTerminal(int(os.Stderr.Fd())),
	}
}

func Test() (*IOStreams, *bytes.Buffer, *bytes.Buffer, *bytes.Buffer) {
	in, out, errOut := &bytes.Buffer{}, &bytes.Buffer{}, &bytes.Buffer{}
	return &IOStreams{In: in, Out: out, ErrOut: errOut}, in, out, errOut
}

func (s *IOStreams) CanPrompt() bool {
	return s.stdinIsTerminal && s.stderrIsTerminal
}

func (s *IOStreams) IsStdoutTTY() bool { return s.stdoutIsTerminal }

func (s *IOStreams) ColorScheme() *ColorScheme {
	return &ColorScheme{Enabled: s.stdoutIsTerminal}
}

func (s *IOStreams) StderrColorScheme() *ColorScheme {
	return &ColorScheme{Enabled: s.stderrIsTerminal}
}

func (s *IOStreams) SetTerminal(stdin, stdout, stderr bool) {
	s.stdinIsTerminal = stdin
	s.stdoutIsTerminal = stdout
	s.stderrIsTerminal = stderr
}

// ReadPassword prompts on stderr and reads one line from stdin without echoing it
// when stdin is a terminal. Otherwise (piped input, tests) it reads the line as is.
// The trailing newline is dropped; nothing else is trimmed, since a password may
// start or end with spaces.
func (s *IOStreams) ReadPassword(prompt string) (string, error) {
	if _, err := fmt.Fprint(s.ErrOut, prompt); err != nil {
		return "", err
	}
	if f, ok := s.In.(*os.File); ok && s.stdinIsTerminal {
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(s.ErrOut)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	return ReadSecretLine(s.In)
}

// ReadSecretLine reads a single secret from r, such as a password piped to
// --password-stdin: everything up to the first newline, with a trailing CR
// dropped. Reading stops at the newline, so the rest of r is left alone.
func ReadSecretLine(r io.Reader) (string, error) {
	var buf bytes.Buffer
	one := make([]byte, 1)
	for {
		n, err := r.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				break
			}
			buf.WriteByte(one[0])
		}
		if errors.Is(err, io.EOF) {
			if buf.Len() == 0 {
				return "", io.ErrUnexpectedEOF
			}
			break
		}
		if err != nil {
			return "", err
		}
	}
	return strings.TrimSuffix(buf.String(), "\r"), nil
}
