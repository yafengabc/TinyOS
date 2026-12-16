#ifndef TINYOS_BINFMT_H
#define TINYOS_BINFMT_H

#include "types.h"
#include "tos.h"

/* Exec interpreter formats (Linux binfmt_script / binfmt_misc analogue).
 *
 * A binfmt handler recognizes a file that is not itself a loadable image
 * (an ELF32/LZ4TOS program) and names the user-space interpreter that runs
 * it.  exec() then launches the interpreter with the original file as an
 * argument; the kernel never parses the script language or bytecode. */
#define BINFMT_LINE_MAX 128
#define BINFMT_ARG_MAX   64
#define BINFMT_MAX_DEPTH 4

struct binfmt_req {
    char interp[TOS_PATH_MAX];
    char arg[BINFMT_ARG_MAX];
    int  has_arg;
};

struct binfmt {
    const char *name;
    /* 1 = matched (req filled), 0 = not this format, -1 = malformed line. */
    int (*probe)(const uint8_t *head, int len, int more,
                 struct binfmt_req *out);
    const char *note;
    uint32_t version;
};

/* Inspect the file at path.  1 = handled by an interpreter (req filled),
 * 0 = not an interpreter format, -1 = malformed interpreter line. */
int binfmt_probe(const char *path, struct binfmt_req *out);

/* /proc/execfmt text section for the registered handlers. */
uint32_t binfmt_text(char *buf, uint32_t cap);

#endif
