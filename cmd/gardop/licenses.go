package main

import (
	"bufio"
	"fmt"
	"io"
	"runtime"
	"strings"
	"text/tabwriter"

	notices "github.com/e14tech/gardop"
)

const licenseSummarySep = "--------"

func printLicenses(w io.Writer) {
	fmt.Fprint(w, licenseOutput())
}

func printVersion(w io.Writer) {
	fmt.Fprint(w, versionOutput())
}

func licenseOutput() string {
	var b strings.Builder
	fmt.Fprintf(&b, "gardop %s, BSD-3-Clause\n", version)
	fmt.Fprintf(&b, "%s\n", gardopCopyright())
	b.WriteByte('\n')
	b.WriteString(builtWithSummary(componentRows(notices.ThirdParty), false))
	b.WriteByte('\n')
	b.WriteString(licenseSummarySep)
	b.WriteByte('\n')
	b.WriteByte('\n')
	b.WriteString(notices.License)
	if !strings.HasSuffix(notices.License, "\n") {
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	b.WriteString(notices.ThirdParty)
	if !strings.HasSuffix(notices.ThirdParty, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

func versionOutput() string {
	var b strings.Builder
	fmt.Fprintf(&b, "gardop %s\n", version)
	fmt.Fprintf(&b, "%s\n", gardopCopyright())
	b.WriteString("License: BSD-3-Clause\n")
	b.WriteByte('\n')
	b.WriteString(builtWithSummary(shortComponentRows(notices.ThirdParty), true))
	b.WriteByte('\n')
	b.WriteString("Run gardop -licenses for the full list and license texts.\n")
	return b.String()
}

func builtWithSummary(rows []licenseRow, shortGoName bool) string {
	var b strings.Builder
	b.WriteString("Built with:\n")
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "component\tversion\tlicense")
	for _, row := range rows {
		name := row.name
		if shortGoName && strings.HasPrefix(row.name, "Go runtime") {
			name = "Go"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", name, row.version, row.license)
	}
	_ = tw.Flush()
	return b.String()
}

func gardopCopyright() string {
	sc := bufio.NewScanner(strings.NewReader(notices.License))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "Copyright") {
			return line
		}
	}
	return "Copyright (c) 2026, Josh"
}

type licenseRow struct {
	name, version, license string
	main                   bool
}

func componentRows(text string) []licenseRow {
	var out []licenseRow
	var row licenseRow
	flush := func() {
		if row.name == "" {
			return
		}
		if strings.HasPrefix(row.name, "Go runtime") {
			row.version = runtime.Version()
		}
		out = append(out, row)
		row = licenseRow{}
	}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "Name:"):
			flush()
			row.name = strings.TrimSpace(strings.TrimPrefix(line, "Name:"))
		case strings.HasPrefix(line, "Version:"):
			row.version = strings.TrimSpace(strings.TrimPrefix(line, "Version:"))
		case strings.HasPrefix(line, "License:"):
			row.license = strings.TrimSpace(strings.TrimPrefix(line, "License:"))
		case strings.HasPrefix(line, "Main:"):
			row.main = strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(line, "Main:")), "yes")
		case strings.HasPrefix(line, "Notes:") || strings.HasPrefix(line, "Source:"):
			flush()
		}
	}
	flush()
	return out
}

// shortComponentRows keeps the Go row, every Main entry whose name is a
// direct go.mod module, and miniaudio. Versions still come from the same
// THIRD_PARTY_LICENSES rows as the full table.
func shortComponentRows(text string) []licenseRow {
	modules := goModModules(notices.GoMod)
	var out []licenseRow
	for _, row := range componentRows(text) {
		if !row.main {
			continue
		}
		if strings.HasPrefix(row.name, "Go runtime") || row.name == "miniaudio" || modules[row.name] {
			out = append(out, row)
		}
	}
	return out
}

func goModModules(mod string) map[string]bool {
	out := map[string]bool{}
	inRequire := false
	sc := bufio.NewScanner(strings.NewReader(mod))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "require (" {
			inRequire = true
			continue
		}
		if inRequire && line == ")" {
			inRequire = false
			continue
		}
		if !inRequire {
			if strings.HasPrefix(line, "require ") {
				fields := strings.Fields(strings.TrimPrefix(line, "require "))
				if len(fields) > 0 {
					out[fields[0]] = true
				}
			}
			continue
		}
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) > 0 {
			out[fields[0]] = true
		}
	}
	return out
}

func licenseSummary(out string) string {
	if i := strings.Index(out, "\n"+licenseSummarySep+"\n"); i >= 0 {
		return out[:i]
	}
	return out
}
