package wpcli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGatewayKeepsWhatAnUnquotedShellKeeps compares CheckGateway with bash,
// which parses the words again after the gateway drops their quoting.
func TestGatewayKeepsWhatAnUnquotedShellKeeps(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a1", "a2"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for value, kept := range map[string]bool{
		"plain": true, "--quiet": true, "-": true, "0": true, "café": true, "a#b": true, "a~b": true, "!x": true,
		"%title%": true, "{{title}}": true, "a,b": true, "a=b": true, "user@example.com": true, "2026-12-24": true,
		"https://example.com/?p=1": true, "https://example.com/a[1]*": true, "/%postname%/": true, "]": true,
		"": false, "a b": false, "a\tb": false, "a\nb": false, "it's": false, `"q"`: false, `a\b`: false,
		"x;true": false, "$(echo x)": false, "$HOME": false, "`echo x`": false, "a&": false, "a|cat": false,
		"a>out": false, "a<a1": false, "(a)": false, "#fff": false, "~": false, "a=~": false, "a:~": false,
		"a*": false, "a?": false, "a[12]": false, "{a,b}": false, "{1..3}": false, "a*://x": false,
		" https://example.com": false, `{"a":1}`: false,
	} {
		t.Run(value, func(t *testing.T) {
			if got := New("option", "update").Arg("k").ValueArg(value).CheckGateway() == nil; got != kept {
				t.Fatalf("kept = %t, want %t", got, kept)
			}
			sh := exec.Command("bash", "-c", `printf '%s\0' `+value)
			sh.Dir = dir
			out, err := sh.Output()
			if same := err == nil && string(out) == value+"\x00"; kept && !same {
				t.Fatalf("bash made %q of it (%v)", out, err)
			}
		})
	}
}

func TestCheckGatewayNamesTheValueWithoutShowingIt(t *testing.T) {
	err := New("post", "create").Flag("post_title", "secret title").CheckGateway()
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{"--post_title", "wp post create", "wp eval-file -", "base64"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error %q shows the value", err)
	}
	if err := New("post", "create").Flag("post_title", "").CheckGateway(); err != nil {
		t.Errorf("--post_title= is one word to the shell: %v", err)
	}
}
