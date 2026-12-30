CC ?= gcc
CFLAGS ?= -std=gnu11 -O2 -fwrapv -Wall -Iinclude -I../user
BUILD := build

.PHONY: all test clean

all: $(BUILD)/csc $(BUILD)/rvm $(BUILD)/rcc

$(BUILD):
	mkdir -p $(BUILD)

$(BUILD)/csc: ../user/csc/csc.c ../user/rir8.h include/lib.h | $(BUILD)
	$(CC) $(CFLAGS) ../user/csc/csc.c -o $@

$(BUILD)/rvm: ../user/rvm/rvm.c ../user/rir8.h include/lib.h | $(BUILD)
	$(CC) $(CFLAGS) ../user/rvm/rvm.c -o $@

$(BUILD)/rcc: ../user/rcc/rcc.c ../user/rcc/rv32.inc include/lib.h | $(BUILD)
	$(CC) $(CFLAGS) -DRCC_ARCH_RV32 ../user/rcc/rcc.c -o $@

test: all
	python tools/test.py
	python tools/check_docs.py

clean:
	rm -rf $(BUILD)
