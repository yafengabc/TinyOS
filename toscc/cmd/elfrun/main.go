// elfrun runs a linked RV32 ELF in the built-in emulator and prints the
// program's exit code and captured stdout. Arguments after the ELF path are
// passed as the guest's argv[1:].
package main

import (
	"fmt"
	"os"

	"toscc/internal/compiler"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: elfrun file.elf [guest args...]")
		os.Exit(2)
	}
	argv := append([]string{os.Args[1]}, os.Args[2:]...)
	res, out, err := compiler.RunRV32ELFArgs(os.Args[1], argv)
	if out != "" {
		fmt.Print(out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "elfrun:", err)
		os.Exit(1)
	}
	if res != 0 {
		fmt.Fprintf(os.Stderr, "elfrun: guest exited with %d\n", res)
		os.Exit(int(res))
	}
}
