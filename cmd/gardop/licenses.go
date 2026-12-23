package main

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	notices "github.com/e14tech/gardop"
)

type licenseComponent struct {
	name    string
	version string
	license string
}

// licenseComponents is the Built with table shared by -version and -licenses.
var licenseComponents = []licenseComponent{
	{"Go runtime and standard library", "Go 1.22.2", "BSD-3-Clause"},
	{"Sun math code (1993)", "Go 1.22.2", "Sun notice"},
	{"Sun math code (2004)", "Go 1.22.2", "Sun notice"},
	{"Cephes math code", "Cephes 2.8", "Cephes notice"},
	{"Lucent / Vita Nuova runtime routines", "Go 1.22.2", "MIT"},
	{"fiat-crypto (edwards25519)", "v0.0.9", "BSD-3-Clause"},
	{"fiat-crypto (nistec)", "v0.0.9", "BSD-3-Clause"},
	{"MD5 assembly", "Go 1.22.2", "public domain"},
	{"CRC32 ppc64le assembly", "Go 1.22.2", "BSD-3-Clause"},
	{"golang.org/x/crypto", "Go 1.22.2", "BSD-3-Clause"},
	{"golang.org/x/net", "Go 1.22.2", "BSD-3-Clause"},
	{"golang.org/x/sys", "Go 1.22.2", "BSD-3-Clause"},
	{"golang.org/x/text", "Go 1.22.2", "BSD-3-Clause"},
	{"github.com/gen2brain/malgo", "v0.11.23", "Unlicense"},
	{"miniaudio", "v0.11.21", "Unlicense or MIT-0"},
	{"Simon Rockliff Reed-Solomon", "1989/1991", "Rockliff notice"},
}

func printVersion(w io.Writer) {
	fmt.Fprintf(w, "gardop %s\n", version)
	writeLicenseSummary(w)
	fmt.Fprintln(w, "Run gardop -licenses for the full license texts.")
}

func printLicenses(w io.Writer) {
	fmt.Fprint(w, licensesText())
}

func licensesText() string {
	var b strings.Builder
	fmt.Fprintf(&b, "gardop %s\n", version)
	writeLicenseSummary(&b)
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

// writeLicenseSummary prints the copyright, license, and Built with table
// used by both -version and -licenses.
func writeLicenseSummary(w io.Writer) {
	fmt.Fprintln(w, "Copyright (c) 2026, Josh")
	fmt.Fprintln(w, "License: BSD-3-Clause")
	fmt.Fprintln(w, "Built with:")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Component\tVersion\tLicense")
	for _, c := range licenseComponents {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", c.name, c.version, c.license)
	}
	_ = tw.Flush()
}
