# toscc/ARM: turn forwarding wrappers into a tail branch (round 82)

Date: 2026-12-24
Change: `goc32/internal/native32/{arm_tailcall.go,arm_tailcall_test.go,peepholethumb.go}`,
`goc32/internal/as/thumb.go`, `goc32/internal/obj/obj.go`, `goc32/internal/ld/link.go`
Target: `arm` (Thumb-2, Cortex-M33), TinyOS user programs
Board: ATK-DNRP2350AM, ARM SMP image, tick 1 kHz, console over USB CDC (COM26)

## What changed

A function whose whole body hands its arguments to one callee and returns that
callee's result does not need a frame, a call or a return:

```
crc16:                        crc16:
	push {lr}                     b.w crcu16
	sub sp, #4
.Lcrc16_entry:
	bl crcu16
.Lret_crc16:
	add sp, #4
	pop {pc}
```

`armForwardTailCalls` matches that shape structurally - exactly one `bl`, nothing
else but a `push {…lr}` / `sub sp, #N` prologue and the mirrored `add sp, #N` /
`pop {…pc}` epilogue, no frame access, no other label or branch, and neither the
entry nor the return label referenced elsewhere in the function.  Because nothing
is reshaped, the callee sees exactly the register arguments the wrapper received.
It runs after `armDropDeadArgSpills`, which is what strips the argument slots and
leaves the frame empty for the match.

The branch itself needed new plumbing: the assembler refuses a plain `b` to a
symbol it cannot resolve in the current section, and the linker only knew the
`bl` PC-relative reloc.  So:

- new pseudo op `goc32jmp <sym>` emitting the B.W T4 base `f000 9000` with a
  relocation instead of a resolved immediate;
- new `obj.ARMB` reloc kind, applied by the linker with the same immediate split
  as `ARMBl` (`encThumbBL`) but with the second halfword base `10 J1 1 J2`
  (`b &^= 0x4000`);
- the pass rewrites the `bl` into `goc32jmp`, and deletes the prologue, epilogue
  and both labels.

28 wrappers match in CoreMark: `crc16`, the `aeabi`/`libgcc` forwarding shims
(`__ashldi3`, `__gtsf2`, …), the `memcpy` aliases, and the `printf` float
forwarders.

Kill switch: `TOSCC_NO_ARMTAILCALL`.

## Result (CoreMark 2000, same session, alternating)

| image | change | ticks | crcfinal |
|---|---|---|---|
| a32 | HEAD `8a0ebcf` | 7908 / 7909 | 0x4983 |
| a33 | + forwarding wrappers become tail branches | **7864 / 7866** | 0x4983 |

−44 ticks (−0.56%).  Image 12888 -> 12880 B.  `crc16` is now a single
instruction, and the whole `crcu32 -> crc16 -> crcu16 -> crcu8` chain costs two
fewer frames per state byte.

## Correctness

- `goc32/internal/native32`: `go vet ./...`, `go test -count=1 ./...` PASS
  (5 new unit tests: wrapper, own work, two calls, referenced return label,
  unbalanced frame).
- `scripts/toscc-behavior.py --arch arm`: NOT COMPLETED for this round - the run died in
  its own `go build` step (`subprocess.TimeoutExpired` after 600 s, see
  `%TEMP%\beh_arm_a33.log`) because the compiler was being rebuilt at the same
  time.  The gate must be re-run before this round is trusted, all the more
  because every forwarder in the image now goes through the new `obj.ARMB` reloc.
- Board: a33 7864/7866, CRC `0x4983`.

## Not run

- T4 soak: NOT RUN.
- RP2040 `scripts/rp2040/accept.py`: NOT RUN.
- ESP32-C3: not applicable.
