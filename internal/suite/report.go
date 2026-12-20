package suite

import (
	"encoding/xml"
	"fmt"
	"strings"
)

type jFailure struct {
	Message string `xml:"message,attr"`
	Type    string `xml:"type,attr,omitempty"`
	Text    string `xml:",chardata"`
}

type jCase struct {
	Name      string    `xml:"name,attr"`
	Classname string    `xml:"classname,attr"`
	Time      string    `xml:"time,attr"`
	Failure   *jFailure `xml:"failure,omitempty"`
	Error     *jFailure `xml:"error,omitempty"`
	Skipped   *struct{} `xml:"skipped,omitempty"`
	SystemOut string    `xml:"system-out,omitempty"` // log() output of scripts
}

type jSuite struct {
	Name      string  `xml:"name,attr"`
	Tests     int     `xml:"tests,attr"`
	Failures  int     `xml:"failures,attr"`
	Errors    int     `xml:"errors,attr"`
	Skipped   int     `xml:"skipped,attr"`
	Time      string  `xml:"time,attr"`
	Timestamp string  `xml:"timestamp,attr"`
	Cases     []jCase `xml:"testcase"`
}

type jSuites struct {
	XMLName  xml.Name `xml:"testsuites"`
	Name     string   `xml:"name,attr"`
	Tests    int      `xml:"tests,attr"`
	Failures int      `xml:"failures,attr"`
	Errors   int      `xml:"errors,attr"`
	Time     string   `xml:"time,attr"`
	Suites   []jSuite `xml:"testsuite"`
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, s)
}

func secs(ms int64) string { return fmt.Sprintf("%.3f", float64(ms)/1000) }

// JUnit renders a result as JUnit XML (one testcase per step), understood by CI systems.
func JUnit(r *SuiteResult) string {
	js := jSuite{Name: r.Suite, Tests: r.Steps, Failures: r.Failed, Errors: r.Errors, Skipped: r.Skipped, Time: secs(r.DurationMs), Timestamp: r.Started}
	for _, c := range r.Cases {
		cn := r.Project + "." + r.Suite + "." + c.Name
		if c.Iteration > 0 {
			cn += fmt.Sprintf("[row %d]", c.Iteration)
		}
		for _, s := range c.Steps {
			tc := jCase{Name: s.Name, Classname: cn, Time: secs(s.DurationMs)}
			if len(s.Log) > 0 {
				tc.SystemOut = clean(strings.Join(s.Log, "\n"))
			}
			switch s.Status {
			case "fail":
				var lines []string
				for _, a := range s.Assertions {
					if !a.Pass {
						lines = append(lines, fmt.Sprintf("%s: %s", a.Label(), a.Message))
					}
				}
				tc.Failure = &jFailure{Message: clean(strings.Join(lines, "; ")), Type: "AssertionFailure", Text: clean(strings.Join(lines, "\n") + "\n\nResponse:\n" + s.Response)}
			case "error":
				tc.Error = &jFailure{Message: clean(s.Error), Type: "Error", Text: clean(s.Error)}
			case "skipped":
				tc.Skipped = &struct{}{}
			}
			js.Cases = append(js.Cases, tc)
		}
	}
	root := jSuites{Name: r.Project, Tests: r.Steps, Failures: r.Failed, Errors: r.Errors, Time: secs(r.DurationMs), Suites: []jSuite{js}}
	b, _ := xml.MarshalIndent(root, "", "  ")
	return xml.Header + string(b) + "\n"
}
