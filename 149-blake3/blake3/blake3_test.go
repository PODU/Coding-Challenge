package blake3

import (
	"encoding/hex"
	"encoding/json"
	"hash"
	"os"
	"testing"
)

var _ hash.Hash = (*Hasher)(nil)

// pattern returns the standard test input: bytes 0..250 repeating.
func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

func hexOut(h *Hasher, n int) string {
	out := make([]byte, n)
	h.Finalize(out)
	return hex.EncodeToString(out)
}

type vectors struct {
	Key           string `json:"key"`
	ContextString string `json:"context_string"`
	Cases         []struct {
		InputLen  int    `json:"input_len"`
		Hash      string `json:"hash"`
		KeyedHash string `json:"keyed_hash"`
		DeriveKey string `json:"derive_key"`
	} `json:"cases"`
}

func loadVectors(t *testing.T) vectors {
	t.Helper()
	data, err := os.ReadFile("testdata/test_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Cases) == 0 {
		t.Fatal("no test cases loaded")
	}
	return v
}

// TestOfficialVectors checks every case of the official test_vectors.json in
// all three modes, with 131-byte extended output and with truncated output.
func TestOfficialVectors(t *testing.T) {
	v := loadVectors(t)
	for _, c := range v.Cases {
		input := pattern(c.InputLen)
		keyed, err := NewKeyed([]byte(v.Key))
		if err != nil {
			t.Fatal(err)
		}
		modes := []struct {
			name string
			h    *Hasher
			want string
		}{
			{"hash", New(), c.Hash},
			{"keyed_hash", keyed, c.KeyedHash},
			{"derive_key", NewDeriveKey(v.ContextString), c.DeriveKey},
		}
		for _, m := range modes {
			m.h.Write(input)
			outLen := len(m.want) / 2
			if got := hexOut(m.h, outLen); got != m.want {
				t.Errorf("len %d %s:\n got %s\nwant %s", c.InputLen, m.name, got, m.want)
			}
			if got := hexOut(m.h, OutLen); got != m.want[:2*OutLen] {
				t.Errorf("len %d %s (32 bytes): got %s", c.InputLen, m.name, got)
			}
		}
	}
}

// TestChallengeVectors covers the digests quoted in the challenge steps.
func TestChallengeVectors(t *testing.T) {
	tests := []struct {
		input  []byte
		outLen int
		want   string
	}{
		{[]byte(""), 32, "af1349b9f5f9a1a6a0404dea36dcc9499bcb25c9adc112b7cc9a93cae41f3262"},
		{[]byte("a"), 32, "17762fddd969a453925d65717ac3eea21320b66b54342fde15128d6caf21215f"},
		{[]byte("hello world"), 32, "d74981efa70a0c880b8d8c1985d075dbcbf679b99a5f9914e5aaf96b831a9e24"},
		{pattern(63), 32, "e9bc37a594daad83be9470df7f7b3798297c3d834ce80ba85d6e207627b7db7b"},
		{pattern(64), 32, "4eed7141ea4a5cd4b788606bd23f46e212af9cacebacdc7d1f4c6dc7f2511b98"},
		{pattern(1025), 32, "d00278ae47eb27b34faecf67b4fe263f82d5412916c1ffd97c8cb7fb814b8444"},
		{pattern(1025), 64, "d00278ae47eb27b34faecf67b4fe263f82d5412916c1ffd97c8cb7fb814b8444" +
			"f4c4a22b4b399155358a994e52bf255de60035742ec71bd08ac275a1b51cc6bf"},
	}
	for _, tt := range tests {
		h := New()
		h.Write(tt.input)
		if got := hexOut(h, tt.outLen); got != tt.want {
			t.Errorf("len %d out %d: got %s want %s", len(tt.input), tt.outLen, got, tt.want)
		}
	}

	keyed, _ := NewKeyed([]byte("whats the Elvish word for friend"))
	keyed.Write(pattern(1025))
	if got, want := hexOut(keyed, 32), "357dc55de0c7e382c900fd6e320acc04146be01db6a8ce7210b7189bd664ea69"; got != want {
		t.Errorf("keyed: got %s want %s", got, want)
	}

	dk := NewDeriveKey("BLAKE3 2019-12-27 16:29:52 test vectors context")
	dk.Write(pattern(1025))
	if got, want := hexOut(dk, 32), "effaa245f065fbf82ac186839a249707c3bddf6d3fdda22d1b95a3c970379bcb"; got != want {
		t.Errorf("derive-key: got %s want %s", got, want)
	}
}

// TestStreaming feeds input in pieces of various sizes, including exact block
// and chunk multiples, which catch finalizing a block or chunk too early.
func TestStreaming(t *testing.T) {
	for _, n := range []int{0, 1, 64, 65, 1024, 1025, 2048, 3072, 5121, 31744, 102400} {
		input := pattern(n)
		want := Sum256(input)
		for _, piece := range []int{1, 7, 63, 64, 65, 1023, 1024, 1025, 4096} {
			h := New()
			for p := input; len(p) > 0; {
				k := min(piece, len(p))
				h.Write(p[:k])
				p = p[k:]
			}
			if got := h.Sum(nil); string(got) != string(want[:]) {
				t.Errorf("len %d in pieces of %d: got %x want %x", n, piece, got, want)
			}
		}
	}
}

// sequential hashes input in small writes, which never take the parallel path.
func sequential(h *Hasher, input []byte) string {
	for p := input; len(p) > 0; {
		k := min(4096, len(p))
		h.Write(p[:k])
		p = p[k:]
	}
	return hexOut(h, 131)
}

// TestParallelMatchesSequential checks the parallel subtree path against the
// plain chunk-by-chunk path in every mode, including writes that start off a
// subtree boundary and inputs that end exactly on one.
func TestParallelMatchesSequential(t *testing.T) {
	key := []byte("whats the Elvish word for friend")
	modes := map[string]func() *Hasher{
		"hash":       New,
		"keyed":      func() *Hasher { h, _ := NewKeyed(key); return h },
		"derive_key": func() *Hasher { return NewDeriveKey("ctx") },
	}
	for _, n := range []int{2*subtreeBytes + 1, 4 * subtreeBytes, 7*subtreeBytes + 12345, 33*subtreeBytes + 1} {
		input := pattern(n)
		for name, mk := range modes {
			want := sequential(mk(), input)
			for _, head := range []int{0, 1, 1024, 5000} {
				h := mk()
				h.Write(input[:head])
				h.Write(input[head:])
				if got := hexOut(h, 131); got != want {
					t.Errorf("%s len %d head %d: parallel mismatch", name, n, head)
				}
			}
		}
	}
}

func TestResetAndFinalizeIdempotent(t *testing.T) {
	h := New()
	h.Write([]byte("some data"))
	a := h.Sum(nil)
	if b := h.Sum(nil); string(a) != string(b) {
		t.Fatal("Sum changed hasher state")
	}
	h.Reset()
	if got := hex.EncodeToString(h.Sum(nil)); got != "af1349b9f5f9a1a6a0404dea36dcc9499bcb25c9adc112b7cc9a93cae41f3262" {
		t.Errorf("after Reset: got %s", got)
	}
}

func TestBadKey(t *testing.T) {
	if _, err := NewKeyed([]byte("too short")); err != ErrKeyLen {
		t.Errorf("got %v, want ErrKeyLen", err)
	}
}

func BenchmarkHash1MiB(b *testing.B) {
	data := pattern(1 << 20)
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		Sum256(data)
	}
}

func BenchmarkHash1MiBSequential(b *testing.B) {
	data := pattern(1 << 20)
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		sequential(New(), data)
	}
}
