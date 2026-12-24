// Package natlas ships the Natlas plugin for Kronos (plugin.yml) inside the binary, so
// `kronos check` validates it and `kronos natlas-plugin` prints it for installing.
package natlas

import _ "embed"

// PluginYML is integrations/natlas/plugin.yml.
//
//go:embed plugin.yml
var PluginYML []byte
