# TinyOS merges tinyos-script into one source tree (2026-12-30)

```text
commit:            c5b74ac9 (toolchain: merge tinyos-script and use one source tree)
                   parent merge: 12209e04 (subtree import of tinyos-script history)
change:            - Import tinyos-script under tinyos-script/ with history; keep
                     its host tests, docs and include/lib.h shim.
                   - Make user/ the single toolchain source: user/csc/csc.c,
                     user/rvm/rvm.c, user/rcc/{rcc.c,rv32.inc,thumb2.inc,thumb1.inc}
                     and user/rir8.h; remove duplicate user/csc/rir8.h and
                     user/rvm/rir8.h and tinyos-script/src duplicates.
                   - Sync complete tinyos-script RIR8 v2 work: RIR8+ ALU ops
                     69..83 plus v2 byte-memory ops 84..97 (LD/ST/ENTER/LOCAL/
                     CALLR/MEMCPY/MEMSET*), rvm v2 runtime, rcc rejects v2.
                   - Bring in the Zig fallback work with clang+lld as the default;
                     update build tests, docs, host Makefile/tools and CI hook.
                   - Replace pinned-copy test with single-source layout guard.
baseline:          21ae0f5a
target/config:     TinyOS default rv32 build + all 21 targets; tinyos-script
                   host tests (C native thumb1/thumb2/rv32)
board/port/image:  host only (no board attached)
toolchain:         go1.27.3 windows/amd64; clang 23.1.4; Python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS
                   - go test ./... -count=1: PASS (cmd/tostest, internal/build,
                     internal/menu; no skips)
                   - go vet ./...: PASS
                   - tinyos-script/tools/test.py: ALL TESTS PASS
                     (49 golden cases RIR8+rvm and native RV32 ELF, plus
                     thumb2/thumb1 49-image checks)
                   - tinyos-script/tools/check_target_build.py --cc clang:
                     TARGET BUILD OK (csc/rvm/rcc against TinyOS headers)
                   - tinyos-script/tools/check_docs.py: DOC CHECK OK (7 files)
T1:                PASS
                   `go run ./cmd/tos build all`: all 21 targets built
T2:                NOT RUN (single-file/merged toolchain build validated in T0;
                   kernel image QEMU smoke not rerun for this tree-layout commit)
T3:                NOT RUN (no board attached)
T4:                NOT RUN
logs:              local temp: merged_tinyos_script_test.log,
                   merged_test_py.log, tinyos_merged_test.log,
                   tinyos_merged_build_all.log
notes:             - Separate checkout ../tinyos-script still exists locally with
                     its local main ahead 2 of its origin/main; its history is
                     included in the merge commit. No push was made to that
                     separate repository.
                   - The acceptance card itself is a follow-up docs commit.
```

## Commands run

```sh
cd tinyos-script
python tools/test.py                    # ALL TESTS PASS
python tools/check_docs.py              # DOC CHECK OK (7 files)
python tools/check_target_build.py --cc clang  # TARGET BUILD OK

cd ..
go build ./...
go vet ./...                            # PASS
go test ./... -count=1                 # PASS
go run ./cmd/tos build -target rv32    # PASS
go run ./cmd/tos build all             # PASS, all 21 targets built
```

## Not run

- T2 kernel QEMU smoke/soak: `NOT RUN`.
- T3 hardware and T4 soak: `NOT RUN`.
