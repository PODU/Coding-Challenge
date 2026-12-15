# BLAKE3 hash — Coding Challenge #149

`ccb3sum`, a from-scratch BLAKE3 implementation in Go with a `b3sum`-compatible
command line. It covers plain hashing, keyed hashing, key derivation and
extended output of any length. Input is streamed, so memory use stays constant,
and large inputs are hashed on all cores.

Source: https://codingchallenges.substack.com/p/coding-challenge-149-blake3-hash

## Build & test

```sh
go build -o ccb3sum .                    # ccb3sum.exe on Windows
go build -o make_input ./cmd/make_input  # test-pattern generator
go vet ./...
go test ./...
go test -run x -bench . ./blake3         # throughput
```

Requires Go 1.24+. Standard library only, no third-party dependencies.

## Usage

```
ccb3sum [OPTIONS] [FILE]...

  -l, --length <LEN>        output length in bytes (default 32)
      --no-names            omit filenames in the output
      --raw                 write raw output bytes instead of hex
                            (single input only, implies --no-names)
      --keyed               keyed mode; the 32-byte key is read from stdin,
                            so data must come from FILE arguments
      --derive-key <CTX>    key derivation mode with the given context string
  -c, --check               read BLAKE3 sums from FILEs and verify them
  -h, --help                show this help
```

No FILE, or `-`, means standard input. Each output line is
`<hex digest>  <name>`, as in `b3sum` and `sha256sum`. Names containing a
backslash or newline are escaped and the line starts with `\`. On Windows,
path separators print as `/`, which is what `b3sum` does too.

Exit status: `0` OK; `1` if any file could not be read, the key was not
exactly 32 bytes, or a `--check` entry failed; `2` on a usage error. A missing
file doesn't stop the run: the other files are still hashed.

### Examples (the challenge's steps)

```sh
make_input 1025 > input_1025.bin                 # bytes 0..250 repeating   (step 0)

printf "hello world" | ccb3sum                   # d74981ef...  -          (step 1)
ccb3sum input_1025.bin                           # d00278ae...             (steps 2-3)
ccb3sum -l 64 input_1025.bin                     # 128 hex chars           (step 4)
ccb3sum - < input_2049.bin                       # 5f4d72f4...  -          (step 5)
ccb3sum input_1024.bin nope.bin input_2048.bin   # 2 digests, 1 error, exit 1 (step 6)
printf "whats the Elvish word for friend" | ccb3sum --keyed input_1025.bin   # 357dc55d... (step 7)
ccb3sum --derive-key "BLAKE3 2019-12-27 16:29:52 test vectors context" input_1025.bin  # effaa245... (step 8)

ccb3sum *.bin > sums.txt && ccb3sum --check sums.txt   # name: OK / FAILED (going further)
```

## How it works

- `blake3/blake3.go` holds the whole algorithm. `compress` is the 7-round
  compression function. `chunkState` chains the 64-byte blocks of one
  1024-byte chunk. `Hasher` keeps a stack of subtree chaining values and merges
  them as chunks complete: after chunk *n*, it does one merge for each
  trailing zero bit of *n*. That gives the tree the spec requires, where the
  left subtree holds the largest power-of-two number of chunks.
- A full block or chunk is only compressed once more input arrives, because
  until then it might be the last one, which needs the `CHUNK_END` or `ROOT`
  flag. This makes the result independent of how the input is split into
  writes. A test checks this with pieces of 1, 63, 64, 65, 1023, 1024, 1025
  and 4096 bytes.
- `Finalize` keeps the root node's inputs and re-runs its compression with
  an increasing output counter, so any output length works and a longer output
  always starts with the shorter one.
- Keyed mode uses the key in place of the IV and sets `KEYED_HASH`.
  Derive-key mode first hashes the context string with `DERIVE_KEY_CONTEXT`,
  then hashes the input under that key with `DERIVE_KEY_MATERIAL`.
- Parallelism: when a write starts on a 64-chunk boundary and holds at least
  two whole 64 KiB subtrees beyond its final byte, those subtrees are hashed on
  separate goroutines. Their roots go onto the same chaining-value stack. The
  last byte always stays in the chunk state, so the root is never part of a
  parallel subtree.
- The CLI reads in 8 MiB blocks with its own loop. It doesn't use
  `io.CopyBuffer`, because `*os.File` implements `io.WriterTo` and
  `io.CopyBuffer` would then pass the data in 32 KiB pieces, which is too
  small for the parallel path.

`Hasher` implements `hash.Hash` (`Write`, `Sum`, `Reset`, `Size`,
`BlockSize`), and `Finalize(out)` gives output of any length.

## Verification

- `go test`: every case in the official
  [`test_vectors.json`](https://github.com/BLAKE3-team/BLAKE3/blob/master/test_vectors/test_vectors.json)
  passes in hash, keyed_hash and derive_key modes, at both 131-byte and
  32-byte output. That covers lengths 0 to 102400, on both sides of every
  block and chunk boundary. The file is in `blake3/testdata`.
- All digests quoted in the challenge match, both in library tests and when
  run through the CLI (steps 1, 3, 4, 7 and 8). The challenge leaves some
  lengths without expected digests: 1024, 2048 and 2049 were checked against
  the official vectors instead, because `b3sum` isn't installed here.
- The parallel path is checked against the sequential path in all three
  modes, for inputs of 2 to 33 subtrees and with writes that start off a
  subtree boundary.
- CLI tests cover stdin and `-`, `--no-names`, the four spellings of `-l`, a
  missing file in the middle of a run, bad key lengths, `--keyed` with no file,
  derive-key with different contexts, `--check` with OK and tampered files,
  `--raw`, and the filename escaping round trip.
- A 2 GB file hashed in 2.7 s with a peak working set of about 20 MB, on an
  i9-13980HX under Windows. The library runs at about 830 MB/s on 1 MiB inputs
  and 265 MB/s single-threaded. It's portable Go with no SIMD, so the official
  `b3sum` will be much faster.
