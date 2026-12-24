package wpcli

import (
	"fmt"
	"strings"
	"unicode"
)

// useEvalFile is how to write a value that wp or the gateway would not take as
// it is.
const useEvalFile = "Pipe PHP to `wp eval-file -` over ssh and pass the value as a base64 argument; " +
	"the README (\"Values wpgo refuses\") has the command"

// CheckOptions returns an error when a value starts with "--": wp reads such a
// word as an option, quoted or not. The error says which value it is and never
// shows it. Flag values are not checked, because wp reads --key=value as one
// word, and command words are not, because they are fixed and raw checks its
// own.
func (c *Command) CheckOptions() error {
	for i, a := range c.args {
		if strings.HasPrefix(a.value, "--") {
			return fmt.Errorf("nothing was sent: argument %d of `wp %s` starts with \"--\", so wp would read it as an option. "+
				useEvalFile, i+1, c.Name())
		}
	}
	return nil
}

// CheckGateway returns an error when WP Engine's SSH gateway would change one
// of the command's values: it drops the quoting Build adds and parses the
// words again. The error says which value it is and never shows it. Command
// words are not checked: they are fixed, and raw checks its own.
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
		useEvalFile, which, c.Name())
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
