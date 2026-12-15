// Package blake3 is a from-scratch implementation of the BLAKE3 hash function:
// plain hashing, keyed hashing, key derivation and extendable output (XOF).
//
// It follows the structure of the BLAKE3 reference implementation. Input is
// split into 1024-byte chunks, each chunk into 64-byte blocks, and chunk
// chaining values are merged pairwise into a binary tree. The tree is built
// incrementally with a stack of subtree chaining values, so memory use stays
// constant no matter how much input is written.
package blake3

import (
	"encoding/binary"
	"errors"
	"math/bits"
	"runtime"
	"sync"
)

const (
	OutLen   = 32   // default digest size in bytes
	KeyLen   = 32   // key size for keyed hashing
	BlockLen = 64   // compression function block size
	ChunkLen = 1024 // leaf size of the hash tree
)

// Domain separation flags, combined into the last word of the compression
// function state.
const (
	chunkStart        = 1 << 0
	chunkEnd          = 1 << 1
	parent            = 1 << 2
	root              = 1 << 3
	keyedHash         = 1 << 4
	deriveKeyContext  = 1 << 5
	deriveKeyMaterial = 1 << 6
)

// iv is the SHA-256 initial hash value, used as the key for unkeyed hashing.
var iv = [8]uint32{
	0x6A09E667, 0xBB67AE85, 0x3C6EF372, 0xA54FF53A,
	0x510E527F, 0x9B05688C, 0x1F83D9AB, 0x5BE0CD19,
}

var msgPermutation = [16]int{2, 6, 3, 10, 7, 0, 4, 13, 1, 11, 12, 5, 9, 14, 15, 8}

// ErrKeyLen is returned by NewKeyed when the key is not exactly 32 bytes.
var ErrKeyLen = errors.New("blake3: key must be exactly 32 bytes")

// g is the quarter-round mixing function, applied to one column or diagonal.
func g(s *[16]uint32, a, b, c, d int, mx, my uint32) {
	s[a] += s[b] + mx
	s[d] = bits.RotateLeft32(s[d]^s[a], -16)
	s[c] += s[d]
	s[b] = bits.RotateLeft32(s[b]^s[c], -12)
	s[a] += s[b] + my
	s[d] = bits.RotateLeft32(s[d]^s[a], -8)
	s[c] += s[d]
	s[b] = bits.RotateLeft32(s[b]^s[c], -7)
}

func round(s *[16]uint32, m *[16]uint32) {
	// Columns.
	g(s, 0, 4, 8, 12, m[0], m[1])
	g(s, 1, 5, 9, 13, m[2], m[3])
	g(s, 2, 6, 10, 14, m[4], m[5])
	g(s, 3, 7, 11, 15, m[6], m[7])
	// Diagonals.
	g(s, 0, 5, 10, 15, m[8], m[9])
	g(s, 1, 6, 11, 12, m[10], m[11])
	g(s, 2, 7, 8, 13, m[12], m[13])
	g(s, 3, 4, 9, 14, m[14], m[15])
}

func permute(m *[16]uint32) {
	var p [16]uint32
	for i, j := range msgPermutation {
		p[i] = m[j]
	}
	*m = p
}

// compress runs the BLAKE3 compression function and returns the full 16-word
// output. The first 8 words are the new chaining value; all 16 are used for
// root output (XOF) blocks.
func compress(cv *[8]uint32, block *[16]uint32, counter uint64, blockLen, flags uint32) [16]uint32 {
	s := [16]uint32{
		cv[0], cv[1], cv[2], cv[3], cv[4], cv[5], cv[6], cv[7],
		iv[0], iv[1], iv[2], iv[3],
		uint32(counter), uint32(counter >> 32), blockLen, flags,
	}
	m := *block
	for r := range 7 {
		round(&s, &m)
		if r < 6 {
			permute(&m)
		}
	}
	for i := range 8 {
		s[i] ^= s[i+8]
		s[i+8] ^= cv[i]
	}
	return s
}

func first8(w [16]uint32) (cv [8]uint32) {
	copy(cv[:], w[:8])
	return cv
}

func wordsFromBytes(b []byte, out []uint32) {
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
}

func keyWords(key []byte) (w [8]uint32) {
	wordsFromBytes(key, w[:])
	return w
}

// output holds the inputs of a compression that has not been run yet. It can
// become either a chaining value (non-root node) or any number of root output
// bytes, depending on what the caller needs.
type output struct {
	inputCV  [8]uint32
	block    [16]uint32
	counter  uint64
	blockLen uint32
	flags    uint32
}

func (o *output) chainingValue() [8]uint32 {
	return first8(compress(&o.inputCV, &o.block, o.counter, o.blockLen, o.flags))
}

// rootBytes fills out with root output, re-running the root compression with
// an incrementing output block counter for every 64 bytes.
func (o *output) rootBytes(out []byte) {
	var buf [BlockLen]byte
	for counter := uint64(0); len(out) > 0; counter++ {
		w := compress(&o.inputCV, &o.block, counter, o.blockLen, o.flags|root)
		for i, x := range w {
			binary.LittleEndian.PutUint32(buf[4*i:], x)
		}
		out = out[copy(out, buf[:]):]
	}
}

// chunkState hashes the blocks of a single chunk. The last block is always
// kept buffered, because only at finalization do we know whether it needs the
// CHUNK_END (and possibly ROOT) flag.
type chunkState struct {
	cv               [8]uint32
	chunkCounter     uint64
	block            [BlockLen]byte
	blockLen         int
	blocksCompressed int
	flags            uint32
}

func newChunkState(key [8]uint32, chunkCounter uint64, flags uint32) chunkState {
	return chunkState{cv: key, chunkCounter: chunkCounter, flags: flags}
}

func (c *chunkState) len() int {
	return BlockLen*c.blocksCompressed + c.blockLen
}

func (c *chunkState) startFlag() uint32 {
	if c.blocksCompressed == 0 {
		return chunkStart
	}
	return 0
}

func (c *chunkState) update(input []byte) {
	for len(input) > 0 {
		// A full buffered block is compressed only once more input arrives,
		// since it might otherwise be the final block of the chunk.
		if c.blockLen == BlockLen {
			var w [16]uint32
			wordsFromBytes(c.block[:], w[:])
			c.cv = first8(compress(&c.cv, &w, c.chunkCounter, BlockLen, c.flags|c.startFlag()))
			c.blocksCompressed++
			c.block = [BlockLen]byte{}
			c.blockLen = 0
		}
		n := copy(c.block[c.blockLen:], input)
		c.blockLen += n
		input = input[n:]
	}
}

func (c *chunkState) output() output {
	o := output{
		inputCV:  c.cv,
		counter:  c.chunkCounter,
		blockLen: uint32(c.blockLen),
		flags:    c.flags | c.startFlag() | chunkEnd,
	}
	// The block buffer is zero beyond blockLen, which is the required padding.
	wordsFromBytes(c.block[:], o.block[:])
	return o
}

func parentOutput(left, right [8]uint32, key [8]uint32, flags uint32) output {
	o := output{inputCV: key, blockLen: BlockLen, flags: parent | flags}
	copy(o.block[:8], left[:])
	copy(o.block[8:], right[:])
	return o
}

// Hasher is an incremental BLAKE3 hasher. It implements hash.Hash, and
// XOF/Finalize give extended output of any length.
type Hasher struct {
	chunk      chunkState
	key        [8]uint32
	flags      uint32
	cvStack    [54][8]uint32 // 2^54 chunks covers the full 2^64-byte input space
	cvStackLen int
}

func newHasher(key [8]uint32, flags uint32) *Hasher {
	return &Hasher{chunk: newChunkState(key, 0, flags), key: key, flags: flags}
}

// New returns a hasher for the default (unkeyed) hash function.
func New() *Hasher {
	return newHasher(iv, 0)
}

// NewKeyed returns a hasher for keyed hashing (a MAC / PRF). The key must be
// exactly 32 bytes.
func NewKeyed(key []byte) (*Hasher, error) {
	if len(key) != KeyLen {
		return nil, ErrKeyLen
	}
	return newHasher(keyWords(key), keyedHash), nil
}

// NewDeriveKey returns a hasher in key derivation mode. The context string
// should be hardcoded, globally unique and application-specific; the key
// material is then written to the returned hasher.
func NewDeriveKey(context string) *Hasher {
	ch := newHasher(iv, deriveKeyContext)
	ch.Write([]byte(context))
	var contextKey [KeyLen]byte
	ch.Finalize(contextKey[:])
	return newHasher(keyWords(contextKey[:]), deriveKeyMaterial)
}

func (h *Hasher) push(cv [8]uint32) {
	h.cvStack[h.cvStackLen] = cv
	h.cvStackLen++
}

func (h *Hasher) pop() [8]uint32 {
	h.cvStackLen--
	return h.cvStack[h.cvStackLen]
}

// addChunkCV adds a finished chunk's chaining value to the tree. Each trailing
// zero bit of totalChunks marks a completed subtree whose two halves can now
// be merged. This lazy merging leaves the left subtree with the largest
// power-of-two number of chunks, as the spec requires.
//
// It also accepts the root of a whole subtree of 2^k chunks, provided the
// caller passes totalChunks >> k: the subtree's internal merges are done.
func (h *Hasher) addChunkCV(cv [8]uint32, totalChunks uint64) {
	for totalChunks&1 == 0 {
		p := parentOutput(h.pop(), cv, h.key, h.flags)
		cv = p.chainingValue()
		totalChunks >>= 1
	}
	h.push(cv)
}

// Write adds input to the hash state. It never returns an error.
func (h *Hasher) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		// Like full blocks, a full chunk is finalized only when more input
		// arrives, because the last chunk may turn out to be the root.
		if h.chunk.len() == ChunkLen {
			cv := h.chunk.output()
			total := h.chunk.chunkCounter + 1
			h.addChunkCV(cv.chainingValue(), total)
			h.chunk = newChunkState(h.key, total, h.flags)
		}
		// On an aligned chunk boundary with plenty of input, hash whole
		// subtrees in parallel. At least one byte is always left over for
		// the chunk state, so the subtrees can never contain the root.
		if h.chunk.len() == 0 && h.chunk.chunkCounter%subtreeChunks == 0 {
			if n := (len(p) - 1) / subtreeBytes; n >= minParallelSubtrees {
				h.addSubtrees(p[:n*subtreeBytes])
				p = p[n*subtreeBytes:]
				continue
			}
		}
		take := min(ChunkLen-h.chunk.len(), len(p))
		h.chunk.update(p[:take])
		p = p[take:]
	}
	return n, nil
}

const (
	subtreeChunks       = 64 // chunks per parallel work unit (a power of two)
	subtreeBytes        = subtreeChunks * ChunkLen
	minParallelSubtrees = 2
)

// addSubtrees hashes input, a whole number of subtrees starting at the
// current (aligned) chunk counter, across goroutines and adds their chaining
// values to the tree in order.
func (h *Hasher) addSubtrees(input []byte) {
	n := len(input) / subtreeBytes
	cvs := make([][8]uint32, n)
	workers := min(runtime.GOMAXPROCS(0), n)
	start := h.chunk.chunkCounter
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := w; i < n; i += workers {
				part := input[i*subtreeBytes : (i+1)*subtreeBytes]
				cvs[i] = subtreeCV(part, start+uint64(i*subtreeChunks), h.key, h.flags)
			}
		}(w)
	}
	wg.Wait()
	for i, cv := range cvs {
		total := start + uint64((i+1)*subtreeChunks)
		h.addChunkCV(cv, total/subtreeChunks)
	}
	h.chunk = newChunkState(h.key, start+uint64(n*subtreeChunks), h.flags)
}

// subtreeCV returns the (non-root) chaining value of a complete subtree whose
// length is a power-of-two number of chunks.
func subtreeCV(input []byte, chunkCounter uint64, key [8]uint32, flags uint32) [8]uint32 {
	if len(input) == ChunkLen {
		c := newChunkState(key, chunkCounter, flags)
		c.update(input)
		o := c.output()
		return o.chainingValue()
	}
	half := len(input) / 2
	left := subtreeCV(input[:half], chunkCounter, key, flags)
	right := subtreeCV(input[half:], chunkCounter+uint64(half/ChunkLen), key, flags)
	p := parentOutput(left, right, key, flags)
	return p.chainingValue()
}

// Finalize fills out with hash output; any length is allowed. The first 32
// bytes are the default digest, and longer outputs extend shorter ones. It
// does not modify the hasher, so more input may still be written afterwards.
func (h *Hasher) Finalize(out []byte) {
	o := h.chunk.output()
	// Merge the remaining subtrees right to left; the last merge is the root.
	for i := h.cvStackLen - 1; i >= 0; i-- {
		o = parentOutput(h.cvStack[i], o.chainingValue(), h.key, h.flags)
	}
	o.rootBytes(out)
}

// Sum appends the 32-byte digest to b and returns the resulting slice.
func (h *Hasher) Sum(b []byte) []byte {
	var d [OutLen]byte
	h.Finalize(d[:])
	return append(b, d[:]...)
}

// Reset returns the hasher to its initial state, keeping its key and mode.
func (h *Hasher) Reset() {
	h.chunk = newChunkState(h.key, 0, h.flags)
	h.cvStackLen = 0
}

func (h *Hasher) Size() int      { return OutLen }
func (h *Hasher) BlockSize() int { return BlockLen }

// Sum256 returns the default 32-byte BLAKE3 digest of data.
func Sum256(data []byte) [OutLen]byte {
	var d [OutLen]byte
	h := New()
	h.Write(data)
	h.Finalize(d[:])
	return d
}
