package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	hash1025  = "d00278ae47eb27b34faecf67b4fe263f82d5412916c1ffd97c8cb7fb814b8444"
	hash2049  = "5f4d72f40d7a5f82b15ca2b2e44b1de3c2ef86c426c95c1af0b6879522563030"
	keyed1025 = "357dc55de0c7e382c900fd6e320acc04146be01db6a8ce7210b7189bd664ea69"
	dk1025    = "effaa245f065fbf82ac186839a249707c3bddf6d3fdda22d1b95a3c970379bcb"
	testKey   = "whats the Elvish word for friend"
	testCtx   = "BLAKE3 2019-12-27 16:29:52 test vectors context"
)

func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

// inputs writes input_N.bin files into a temp dir and chdirs there, so the
// printed names are the plain file names.
func inputs(t *testing.T, lens ...int) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range lens {
		name := filepath.Join(dir, "input_"+strconv.Itoa(n)+".bin")
		if err := os.WriteFile(name, pattern(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
}

func runCLI(stdin string, args ...string) (stdout, stderr string, code int) {
	var o, e bytes.Buffer
	code = run(args, strings.NewReader(stdin), &o, &e)
	return o.String(), e.String(), code
}

func TestStdinAndNames(t *testing.T) {
	inputs(t, 1025, 2049)
	data := string(pattern(2049))
	cases := []struct {
		stdin string
		args  []string
		want  string
	}{
		{"", nil, "af1349b9f5f9a1a6a0404dea36dcc9499bcb25c9adc112b7cc9a93cae41f3262  -\n"},
		{data, nil, hash2049 + "  -\n"},
		{data, []string{"-"}, hash2049 + "  -\n"},
		{"", []string{"--no-names", "input_2049.bin"}, hash2049 + "\n"},
		{"", []string{"input_1025.bin", "input_2049.bin"},
			hash1025 + "  input_1025.bin\n" + hash2049 + "  input_2049.bin\n"},
	}
	for _, c := range cases {
		out, errOut, code := runCLI(c.stdin, c.args...)
		if out != c.want || code != 0 || errOut != "" {
			t.Errorf("%v: got %q (code %d, stderr %q), want %q", c.args, out, code, errOut, c.want)
		}
	}
}

func TestLength(t *testing.T) {
	inputs(t, 64, 1025)
	out, _, _ := runCLI("", "-l", "64", "--no-names", "input_1025.bin")
	want := hash1025 + "f4c4a22b4b399155358a994e52bf255de60035742ec71bd08ac275a1b51cc6bf\n"
	if out != want {
		t.Errorf("-l 64: got %q", out)
	}
	for _, args := range [][]string{{"--length", "16"}, {"--length=16"}, {"-l16"}, {"-l=16"}} {
		out, _, _ := runCLI("", append(args, "input_64.bin")...)
		if out != "4eed7141ea4a5cd4b788606bd23f46e2  input_64.bin\n" {
			t.Errorf("%v: got %q", args, out)
		}
	}
}

func TestMissingFileContinues(t *testing.T) {
	inputs(t, 1025, 2049)
	out, errOut, code := runCLI("", "input_1025.bin", "does_not_exist.bin", "input_2049.bin")
	if code == 0 {
		t.Error("want non-zero exit")
	}
	if strings.Count(out, "\n") != 2 || !strings.Contains(errOut, "does_not_exist.bin") {
		t.Errorf("stdout %q stderr %q", out, errOut)
	}
}

func TestKeyed(t *testing.T) {
	inputs(t, 1025)
	out, _, code := runCLI(testKey, "--keyed", "--no-names", "input_1025.bin")
	if out != keyed1025+"\n" || code != 0 {
		t.Errorf("got %q code %d", out, code)
	}
	for _, key := range []string{"too short", testKey + "!", ""} {
		if _, errOut, code := runCLI(key, "--keyed", "input_1025.bin"); code == 0 || errOut == "" {
			t.Errorf("key %q: want error", key)
		}
	}
	if _, _, code := runCLI(testKey, "--keyed"); code == 0 {
		t.Error("--keyed without files should fail")
	}
}

func TestDeriveKey(t *testing.T) {
	inputs(t, 1025)
	out, _, _ := runCLI("", "--derive-key", testCtx, "--no-names", "input_1025.bin")
	if out != dk1025+"\n" {
		t.Errorf("got %q", out)
	}
	other, _, _ := runCLI("", "--derive-key", "other context", "--no-names", "input_1025.bin")
	if other == out || other == hash1025+"\n" || other == keyed1025+"\n" {
		t.Errorf("different context gave non-distinct digest %q", other)
	}
}

func TestCheck(t *testing.T) {
	inputs(t, 1025, 2049)
	sums, _, _ := runCLI("", "input_1025.bin", "input_2049.bin")
	os.WriteFile("sums.txt", []byte(sums), 0o644)
	out, _, code := runCLI("", "--check", "sums.txt")
	if code != 0 || strings.Count(out, ": OK") != 2 {
		t.Errorf("check ok: %q code %d", out, code)
	}

	os.WriteFile("input_2049.bin", []byte("tampered"), 0o644)
	out, errOut, code := runCLI("", "-c", "sums.txt")
	if code == 0 || !strings.Contains(out, "input_2049.bin: FAILED") || !strings.Contains(errOut, "did NOT match") {
		t.Errorf("check fail: %q %q code %d", out, errOut, code)
	}
}

func TestRaw(t *testing.T) {
	inputs(t, 64, 1025)
	out, _, _ := runCLI("", "--raw", "-l", "8", "input_64.bin")
	if out != "\x4e\xed\x71\x41\xea\x4a\x5c\xd4" {
		t.Errorf("got %x", out)
	}
	if _, _, code := runCLI("", "--raw", "input_64.bin", "input_1025.bin"); code == 0 {
		t.Error("--raw with two files should fail")
	}
}

func TestEscapeRoundTrip(t *testing.T) {
	for _, name := range []string{"plain.txt", "new\nline", `back\slash`} {
		esc, prefix := escapeName(name)
		line := prefix + "00  " + esc
		_, got, ok := parseCheckLine(line)
		want := filepath.ToSlash(name)
		if !ok || got != want {
			t.Errorf("%q: line %q parsed to %q", name, line, got)
		}
	}
}
