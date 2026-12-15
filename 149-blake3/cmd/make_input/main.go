// Command make_input writes the BLAKE3 test vector input pattern to stdout:
// N bytes counting 0, 1, ..., 250 and wrapping back to 0.
//
//	make_input 1025 > input_1025.bin
package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: make_input N")
		os.Exit(2)
	}
	n, err := strconv.Atoi(os.Args[1])
	if err != nil || n < 0 {
		fmt.Fprintf(os.Stderr, "make_input: invalid length %q\n", os.Args[1])
		os.Exit(2)
	}
	w := bufio.NewWriter(os.Stdout)
	for i := range n {
		w.WriteByte(byte(i % 251))
	}
	if err := w.Flush(); err != nil {
		fmt.Fprintln(os.Stderr, "make_input:", err)
		os.Exit(1)
	}
}
