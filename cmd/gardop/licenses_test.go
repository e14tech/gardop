package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLicensesOutput(t *testing.T) {
	out := licensesText()

	license, err := os.ReadFile(repoFile(t, "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, string(license)) {
		t.Fatal("licenses output is missing gardop LICENSE text")
	}

	thirdParty, err := os.ReadFile(repoFile(t, "THIRD_PARTY_LICENSES"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, string(thirdParty)) {
		t.Fatal("licenses output is missing THIRD_PARTY_LICENSES text")
	}

	table := builtWithTable(t, out)
	checkLicenseTable(t, table)

	mod, err := os.ReadFile(repoFile(t, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, module := range goModRequires(string(mod)) {
		if !tableHasComponent(table, module) {
			t.Errorf("license table is missing compiled module %s", module)
		}
		if !strings.Contains(string(thirdParty), module) {
			t.Errorf("THIRD_PARTY_LICENSES is missing compiled module %s", module)
		}
	}
}

func TestVersionOutput(t *testing.T) {
	var b strings.Builder
	printVersion(&b)
	out := b.String()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) == 0 || lines[0] != "gardop "+version {
		t.Fatalf("first -version line = %q, want %q", lines[0], "gardop "+version)
	}
	if strings.Contains(out, "BSD 3-Clause License") {
		t.Fatal("-version printed the full gardop LICENSE text")
	}
	if strings.Contains(out, "gardop third-party licenses") {
		t.Fatal("-version printed the full THIRD_PARTY_LICENSES text")
	}
	if !strings.Contains(out, "Copyright (c) 2026, Josh") {
		t.Fatal("-version is missing the copyright line")
	}
	if !strings.Contains(out, "License: BSD-3-Clause") {
		t.Fatal("-version is missing License: BSD-3-Clause")
	}
	if !strings.Contains(out, "Built with:") {
		t.Fatal("-version is missing Built with:")
	}
	if !strings.Contains(out, "Run gardop -licenses for the full license texts.") {
		t.Fatal("-version is missing the -licenses pointer")
	}

	table := builtWithTable(t, out)
	checkLicenseTable(t, table)

	var licenses strings.Builder
	printLicenses(&licenses)
	if builtWithTable(t, licenses.String()) != table {
		t.Fatal("-version and -licenses Built with tables differ")
	}
}

func checkLicenseTable(t *testing.T, table string) {
	t.Helper()
	if !tableHasComponent(table, "Go") {
		t.Error("license table is missing Go")
	}
	if !tableHasComponent(table, "miniaudio") {
		t.Error("license table is missing miniaudio")
	}
	for _, line := range strings.Split(strings.TrimSuffix(table, "\n"), "\n") {
		if utf8.RuneCountInString(line) > 100 {
			t.Errorf("license table row exceeds 100 columns: %q", line)
		}
	}
}

func builtWithTable(t *testing.T, out string) string {
	t.Helper()
	const marker = "Built with:\n"
	i := strings.Index(out, marker)
	if i < 0 {
		t.Fatal("output is missing Built with:")
	}
	rest := out[i+len(marker):]
	if j := strings.Index(rest, "\n\n"); j >= 0 {
		rest = rest[:j+1]
	}
	if j := strings.Index(rest, "Run gardop -licenses"); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

func tableHasComponent(table, name string) bool {
	for _, line := range strings.Split(table, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if name == "Go" {
			if strings.HasPrefix(line, "Go ") || strings.HasPrefix(line, "Go\t") || strings.HasPrefix(line, "Go runtime") {
				return true
			}
			continue
		}
		if strings.Contains(line, name) {
			return true
		}
	}
	return false
}

func repoFile(t *testing.T, name string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", name)
}

func goModRequires(mod string) []string {
	var modules []string
	inRequire := false
	for _, line := range strings.Split(mod, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if line == "require (" {
			inRequire = true
			continue
		}
		if inRequire && line == ")" {
			inRequire = false
			continue
		}
		if strings.HasPrefix(line, "require ") {
			fields := strings.Fields(strings.TrimPrefix(line, "require "))
			if len(fields) > 0 {
				modules = append(modules, fields[0])
			}
			continue
		}
		if inRequire {
			fields := strings.Fields(line)
			if len(fields) > 0 {
				modules = append(modules, fields[0])
			}
		}
	}
	return modules
}
