// Package notices embeds gardop's LICENSE and THIRD_PARTY_LICENSES so the
// command-line --licenses output and the files on disk stay the same text.
package notices

import _ "embed"

// License is the contents of the repository LICENSE file.
//
//go:embed LICENSE
var License string

// ThirdParty is the contents of the repository THIRD_PARTY_LICENSES file.
//
//go:embed THIRD_PARTY_LICENSES
var ThirdParty string

// GoMod is the contents of the repository go.mod file.
//
//go:embed go.mod
var GoMod string
