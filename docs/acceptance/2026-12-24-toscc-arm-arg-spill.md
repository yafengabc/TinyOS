# toscc/ARM: drop dead argument spills at the entry label (round 81)

Date: 2026-12-24
Change: `goc32/internal/native32/{arm_argspill.go,arm_argspill_test.go,peepholethumb.go}`
Target: `arm` (Thumb-2, Cortex-M33), TinyOS user programs
Board: ATK-DNRP2350AM, ARM SMP image, tick 1 kHz, console over USB CDC (COM26)

## What changed

Every function that takes arguments stores them into frame slots in the
prologue and then loads them straight back after the `.L<fn>_entry:` label,
because that label is a join point the emitter cannot prove single-entry.  For a
wrapper the whole body was argument bookkeeping:

```
crc16:
	push {lr}
	sub sp, #20
	str r0, [sp, #8]      ; dead
	str r1, [sp, #12]     ; dead
.Lcrc16_entry:
	ldr r0, [sp, #8]      ; dead
	ldr r1, [sp, #12]     ; dead
	bl crcu16
	add sp, #20
	pop {pc}
```

`armDropDeadArgSpills` removes the reload, and the store as well when nothing
else reads the slot:

- the store precedes the entry label and the first read of the slot after it
  loads the same register;
- the register is not written between the store and that load, and no call or
  branch sits in between;
- nothing in the function references the entry label (no branch can enter past
  the prologue);
- the slot has no sized access (`ldrb`/`ldrh`/`ldrsb`/`ldrsh`), and no frame
  address escapes through `add rX, sp, #imm` / `adds rX, sp, #imm` /
  `mov rX, sp`;
- the store is dropped only when the slot is read exactly once in the whole
  function; a second reader keeps it, and then only the dead reload goes.

This is deliberately much narrower than the label-transparent slot forwarding
measured at +19 ticks in round 77, which dropped live slots across every label.

Kill switch: `TOSCC_NO_ARMARGSPILL`.

## Result (CoreMark 2000, same session, alternating)

| image | change | ticks | crcfinal |
|---|---|---|---|
| a31 | HEAD `d6f2b17` | 7947 / 7947 | 0x4983 |
| a32 | + dead argument spill removal | **7907 / 7907** | 0x4983 |

−40 ticks (−0.50%).  Frame traffic drops from 3091 to 2830 references over the
whole image (261 instructions), image 12938 -> 12888 B.  `crc16` loses four of
its ten instructions and `crcu16` its entry reload; the `crcu32 -> crc16 ->
crcu16 -> crcu8` chain is walked once per state byte, which is why removing
entry bookkeeping from wrappers pays.

## Correctness

- `goc32/internal/native32`: `go vet ./...`, `go test -count=1 ./...` PASS
  (6 new unit tests: wrapper, branch into the label, reused slot, clobbered
  register, escaped frame, load into a different register).
- `scripts/toscc-behavior.py --arch arm`: `ALL TESTS PASS` - raw log
  `%TEMP%\beh_arm_a32.log`.
- Board: a32 7907/7907, CRC `0x4983`.

## Not run

- T4 soak: NOT RUN.
- RP2040 `scripts/rp2040/accept.py`: NOT RUN.
- ESP32-C3: not applicable.
