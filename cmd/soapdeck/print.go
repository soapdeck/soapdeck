package main

import (
	"io"
	"os"
	"strings"
)

// stdout and stderr are where the commands print. Names, messages and script output come from projects and servers, so
// characters that control a terminal (or reverse the text) are replaced.
var stdout, stderr io.Writer = plainText{&os.Stdout}, plainText{&os.Stderr}

type plainText struct{ f **os.File }

func (p plainText) Write(b []byte) (int, error) {
	s := strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r < 0x20, r >= 0x7f && r < 0xa0, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return '\ufffd'
		}
		return r
	}, string(b))
	if _, err := io.WriteString(*p.f, s); err != nil {
		return 0, err
	}
	return len(b), nil
}
