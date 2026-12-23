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
	b.WriteString(builtWithSummary())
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
	b.WriteString(builtWithSummary())
	b.WriteByte('\n')
	b.WriteString("Run gardop -licenses for the full license texts.\n")
	return b.String()
}

func builtWithSummary() string {
	var b strings.Builder
	b.WriteString("Built with:\n")
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "component\tversion\tlicense")
	for _, row := range componentRows(notices.ThirdParty) {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", row.name, row.version, row.license)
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
		case strings.HasPrefix(line, "Notes:") || strings.HasPrefix(line, "Source:"):
			flush()
		}
	}
	flush()
	return out
}

func licenseSummary(out string) string {
	if i := strings.Index(out, "\n"+licenseSummarySep+"\n"); i >= 0 {
		return out[:i]
	}
	return out
}
