package store

import (
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Text returns a string node that PyYAML (YAML 1.1) reads back as the same string:
// single-quoted when PyYAML would take it for a bool, number, null, date or merge key.
func Text(s string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	if PyImplicit(s) {
		n.Style = yaml.SingleQuotedStyle
	}
	return n
}

// Number returns a plain float/int node as written (e.g. "12.5").
func Number(s string) *yaml.Node {
	tag := "!!float"
	if intRe.MatchString(s) {
		tag = "!!int"
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: s}
}

// Bool returns a true/false node.
func Bool(b bool) *yaml.Node {
	v := "false"
	if b {
		v = "true"
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: v}
}

// PyImplicit reports whether PyYAML's resolvers would turn the plain scalar s into something
// other than a string (bool, int, float, null, timestamp, merge, value), like yaml.safe_dump checks.
func PyImplicit(s string) bool {
	if s == "" || s == "~" || s == "<<" || s == "=" {
		return true
	}
	for _, re := range pyResolvers {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

var (
	intRe       = regexp.MustCompile(`^[-+]?[0-9]+$`)
	pyResolvers = []*regexp.Regexp{
		regexp.MustCompile(`^(?:yes|Yes|YES|no|No|NO|true|True|TRUE|false|False|FALSE|on|On|ON|off|Off|OFF|y|Y|n|N)$`),
		regexp.MustCompile(`^(?:~|null|Null|NULL)$`),
		regexp.MustCompile(`^[-+]?(?:0b[0-1_]+|0[0-7_]+|(?:0|[1-9][0-9_]*)|0x[0-9a-fA-F_]+|[1-9][0-9_]*(?::[0-5]?[0-9])+)$`),
		regexp.MustCompile(`^(?:[-+]?(?:[0-9][0-9_]*)\.[0-9_]*(?:[eE][-+][0-9]+)?|\.[0-9_]+(?:[eE][-+][0-9]+)?|[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+\.[0-9_]*|[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN))$`),
		regexp.MustCompile(`^(?:[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]|[0-9][0-9][0-9][0-9]-[0-9][0-9]?-[0-9][0-9]?(?:[Tt]|[ \t]+)[0-9][0-9]?:[0-9][0-9]:[0-9][0-9](?:\.[0-9]*)?(?:[ \t]*(?:Z|[-+][0-9][0-9]?(?::[0-9][0-9])?))?)$`),
	}
)

// Lines returns a literal block node (|) for multi-line text such as a log tail.
func Lines(s string) *yaml.Node {
	s = strings.TrimRight(s, "\n")
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	if strings.Contains(s, "\n") {
		n.Style = yaml.LiteralStyle
	} else if PyImplicit(s) {
		n.Style = yaml.SingleQuotedStyle
	}
	return n
}
