// Command ccb3sum prints or checks BLAKE3 checksums, compatible with b3sum.
package main

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"ccb3sum/blake3"
)

const usage = `Usage: ccb3sum [OPTIONS] [FILE]...

Print or check BLAKE3 checksums. With no FILE, or when FILE is -, read
standard input.

Options:
  -l, --length <LEN>        output length in bytes (default 32)
      --no-names            omit filenames in the output
      --raw                 write raw output bytes instead of hex
                            (single input only, implies --no-names)
      --keyed               keyed mode; the 32-byte key is read from stdin,
                            so data must come from FILE arguments
      --derive-key <CTX>    key derivation mode with the given context string
  -c, --check               read BLAKE3 sums from FILEs and verify them
  -h, --help                show this help
`

// bufSize is large enough that each read covers many 64 KiB subtrees, so the
// hasher can spread them across cores.
const bufSize = 8 << 20

type options struct {
	length    int
	noNames   bool
	raw       bool
	keyed     bool
	deriveKey *string
	check     bool
	files     []string
}

func parseArgs(args []string) (*options, error) {
	o := &options{length: blake3.OutLen}
	lengthSet := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.files = append(o.files, args[i+1:]...)
			break
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			o.files = append(o.files, a)
			continue
		}
		name, val, hasVal := strings.Cut(a, "=")
		// Fetch an option's value from "--opt=v", "-lv", or the next argument.
		value := func() (string, error) {
			if hasVal {
				return val, nil
			}
			if name == "-l" && len(a) > 2 {
				return a[2:], nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("option %s requires a value", name)
			}
			i++
			return args[i], nil
		}
		if strings.HasPrefix(name, "-l") && !strings.HasPrefix(name, "--") && name != "-l" {
			name, hasVal = "-l", false // "-l64" form
		}
		switch name {
		case "-l", "--length":
			v, err := value()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("invalid length %q", v)
			}
			o.length, lengthSet = n, true
		case "--no-names":
			o.noNames = true
		case "--raw":
			o.raw = true
		case "--keyed":
			o.keyed = true
		case "--derive-key":
			v, err := value()
			if err != nil {
				return nil, err
			}
			o.deriveKey = &v
		case "-c", "--check":
			o.check = true
		case "-h", "--help":
			return nil, errHelp
		default:
			return nil, fmt.Errorf("unknown option %s", a)
		}
	}
	if o.keyed && o.deriveKey != nil {
		return nil, errors.New("--keyed and --derive-key cannot be used together")
	}
	if o.check && (lengthSet || o.raw || o.noNames) {
		return nil, errors.New("--check cannot be combined with --length, --raw or --no-names")
	}
	if len(o.files) == 0 {
		o.files = []string{"-"}
	}
	if o.raw && len(o.files) > 1 {
		return nil, errors.New("--raw can only be used with a single input")
	}
	if o.keyed && slices.Contains(o.files, "-") {
		return nil, errors.New("--keyed reads the key from stdin, so input must come from FILE arguments")
	}
	return o, nil
}

var errHelp = errors.New("help")

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	o, err := parseArgs(args)
	if err == errHelp {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "ccb3sum: %v\n\n%s", err, usage)
		return 2
	}

	newHasher := func() *blake3.Hasher { return blake3.New() }
	switch {
	case o.keyed:
		key, err := io.ReadAll(io.LimitReader(stdin, blake3.KeyLen+1))
		if err != nil {
			fmt.Fprintf(stderr, "ccb3sum: reading key: %v\n", err)
			return 1
		}
		if len(key) != blake3.KeyLen {
			fmt.Fprintf(stderr, "ccb3sum: key must be exactly %d bytes, got %s\n", blake3.KeyLen, describeLen(len(key)))
			return 1
		}
		newHasher = func() *blake3.Hasher { h, _ := blake3.NewKeyed(key); return h }
	case o.deriveKey != nil:
		ctx := *o.deriveKey
		newHasher = func() *blake3.Hasher { return blake3.NewDeriveKey(ctx) }
	}

	out := bufio.NewWriter(stdout)
	defer out.Flush()
	s := &summer{newHasher: newHasher, stdin: stdin, buf: make([]byte, bufSize)}

	if o.check {
		return s.checkAll(o.files, out, stderr)
	}

	status := 0
	for _, name := range o.files {
		digest, err := s.sum(name, o.length)
		if err != nil {
			out.Flush()
			fmt.Fprintf(stderr, "ccb3sum: %s: %v\n", name, unwrapPathErr(err))
			status = 1
			continue
		}
		switch {
		case o.raw:
			out.Write(digest)
		case o.noNames:
			fmt.Fprintln(out, hex.EncodeToString(digest))
		default:
			escaped, prefix := escapeName(name)
			fmt.Fprintf(out, "%s%s  %s\n", prefix, hex.EncodeToString(digest), escaped)
		}
	}
	return status
}

func describeLen(n int) string {
	if n > blake3.KeyLen {
		return "more"
	}
	return strconv.Itoa(n)
}

type summer struct {
	newHasher func() *blake3.Hasher
	stdin     io.Reader
	buf       []byte
}

// sum streams the named file (or stdin for "-") through a fresh hasher and
// returns outLen bytes of output.
func (s *summer) sum(name string, outLen int) ([]byte, error) {
	r := s.stdin
	if name != "-" {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			return nil, errors.New("is a directory")
		}
		r = f
	}
	// Read manually rather than with io.CopyBuffer: *os.File implements
	// io.WriterTo, which would bypass our big buffer and feed the hasher
	// 32 KiB at a time, too little for it to hash in parallel.
	h := s.newHasher()
	for {
		n, err := io.ReadFull(r, s.buf)
		h.Write(s.buf[:n])
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	digest := make([]byte, outLen)
	h.Finalize(digest)
	return digest, nil
}

// checkAll verifies every "<hex>  <name>" line in the given checksum files.
func (s *summer) checkAll(lists []string, out *bufio.Writer, stderr io.Writer) int {
	status := 0
	failed := 0
	for _, list := range lists {
		var r io.Reader = s.stdin
		if list != "-" {
			f, err := os.Open(list)
			if err != nil {
				out.Flush()
				fmt.Fprintf(stderr, "ccb3sum: %s: %v\n", list, unwrapPathErr(err))
				status = 1
				continue
			}
			defer f.Close()
			r = f
		}
		sc := bufio.NewScanner(r)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			line := strings.TrimSuffix(sc.Text(), "\r")
			if line == "" {
				continue
			}
			want, name, ok := parseCheckLine(line)
			if !ok {
				out.Flush()
				fmt.Fprintf(stderr, "ccb3sum: %s:%d: invalid checksum line\n", list, lineNo)
				status = 1
				continue
			}
			got, err := s.sum(name, len(want))
			switch {
			case err != nil:
				out.Flush()
				fmt.Fprintf(stderr, "ccb3sum: %s: %v\n", name, unwrapPathErr(err))
				fmt.Fprintf(out, "%s: FAILED\n", name)
				failed++
			case string(got) != string(want):
				fmt.Fprintf(out, "%s: FAILED\n", name)
				failed++
			default:
				fmt.Fprintf(out, "%s: OK\n", name)
			}
		}
		if err := sc.Err(); err != nil {
			out.Flush()
			fmt.Fprintf(stderr, "ccb3sum: %s: %v\n", list, err)
			status = 1
		}
	}
	if failed > 0 {
		out.Flush()
		fmt.Fprintf(stderr, "ccb3sum: WARNING: %d computed checksum(s) did NOT match\n", failed)
		status = 1
	}
	return status
}

// parseCheckLine splits "<hex>  <name>", undoing filename escaping.
func parseCheckLine(line string) (digest []byte, name string, ok bool) {
	escaped := strings.HasPrefix(line, `\`)
	if escaped {
		line = line[1:]
	}
	hexPart, name, found := strings.Cut(line, "  ")
	if !found || name == "" || len(hexPart)%2 != 0 {
		return nil, "", false
	}
	digest, err := hex.DecodeString(hexPart)
	if err != nil || len(digest) == 0 {
		return nil, "", false
	}
	if escaped {
		name = unescapeName(name)
	}
	return digest, name, true
}

// escapeName follows the sha256sum convention: names containing a backslash
// or newline are escaped and the line gets a leading backslash. Like b3sum,
// Windows path separators are printed as forward slashes first.
func escapeName(name string) (string, string) {
	name = filepath.ToSlash(name)
	if !strings.ContainsAny(name, "\\\n\r") {
		return name, ""
	}
	r := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`)
	return r.Replace(name), `\`
}

func unescapeName(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// unwrapPathErr drops the "open <name>:" prefix, since callers print the name.
func unwrapPathErr(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
