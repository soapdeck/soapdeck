package wsdl

import (
	"os"
	"strings"
	"testing"
)

func TestLoadFilesResolvesImports(t *testing.T) {
	calc, _ := os.ReadFile("../../testdata/calc.wsdl")
	common, _ := os.ReadFile("../../testdata/common.xsd")
	d, err := LoadFiles("calc.wsdl", map[string][]byte{"calc.wsdl": calc, "schemas/common.xsd": common})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings) > 0 {
		t.Fatalf("warnings: %v", d.Warnings)
	}
	if len(d.Services) == 0 || len(d.Services[0].Ports) == 0 || len(d.Services[0].Ports[0].Operations) == 0 {
		t.Fatalf("no operations: %+v", d)
	}
	if len(d.Documents) != 2 {
		t.Fatalf("documents = %v, want calc.wsdl and common.xsd", d.Documents)
	}
}

func TestLoadFilesMissingImportWarns(t *testing.T) {
	calc, _ := os.ReadFile("../../testdata/calc.wsdl")
	d, err := LoadFiles("calc.wsdl", map[string][]byte{"calc.wsdl": calc})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings) == 0 || !strings.Contains(strings.Join(d.Warnings, " "), "add common.xsd") {
		t.Fatalf("warnings = %v, want a hint to add common.xsd", d.Warnings)
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		`dir\a.xsd`:                        "dir/a.xsd",
		"./x/../a.xsd":                     "a.xsd",
		"https://h.example/s/a.xsd?wsdl=1": "s/a.xsd",
		"/abs/a.wsdl":                      "abs/a.wsdl",
	} {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q, want %q", in, got, want)
		}
	}
}
