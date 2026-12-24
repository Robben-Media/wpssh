package wpcli

import (
	"fmt"
	"strings"
	"unicode"
)

// CheckGateway returns an error when WP Engine's SSH gateway would change one
// of the command's values. The gateway drops the quoting Build adds and has a
// shell parse the words again, so a value with a space is split and $(id)
// runs. The error says which value it is and never shows it. Command words
// are not checked: they are fixed, and raw checks its own.
func (c *Command) CheckGateway() error {
	for i, a := range c.args {
		if !gatewayKeeps(a.value) {
			return c.gatewayError(fmt.Sprintf("argument %d", i+1))
		}
	}
	for k, v := range c.flags {
		if !gatewayKeeps("--" + k + "=" + v) {
			return c.gatewayError("--" + k)
		}
	}
	return nil
}

func (c *Command) gatewayError(which string) error {
	return fmt.Errorf("nothing was sent: WP Engine's SSH gateway drops quoting and would change %s of `wp %s`, "+
		"because it is empty or holds a space, a line break or shell syntax. "+
		"Pipe PHP to `wp eval-file -` over ssh and pass the value as a base64 argument; "+
		"the README (\"Values on WP Engine\") has the command", which, c.Name())
}

// gatewayKeeps reports whether a shell passes word on unchanged without
// quotes.
func gatewayKeeps(word string) bool {
	if word == "" || word[0] == '#' {
		return false
	}
	if strings.ContainsFunc(word, unicode.IsControl) || strings.ContainsAny(word, " '\"\\$`;&|<>()") {
		return false
	}
	// Braces expand only around a comma or a range.
	if strings.Contains(word, "{") && (strings.Contains(word, ",") || strings.Contains(word, "..")) {
		return false
	}
	// A glob after a URL's scheme matches no file: that needs a directory
	// such as "https:".
	beforeURL, _, _ := strings.Cut(word, "://")
	if strings.ContainsAny(beforeURL, "*?[") {
		return false
	}
	return word[0] != '~' && !strings.Contains(word, "=~") && !strings.Contains(word, ":~")
}
