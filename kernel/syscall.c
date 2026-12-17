#include "tos.h"
#include "tos_abi.h"
#include "tos_abi_asserts.h"   /* offset asserts: kernel only, goc32 cannot parse them */
#include "remote_ep.h"
#include "console.h"
#include "ramdisk.h"
#include "devfs.h"
#include "heap.h"
#include "platform.h"
#include "process.h"
#include "binfmt.h"
#include "periph.h"
#include "tty.h"
#include "elf.h"
#include "string.h"
#include "mailbox.h"

#define MAX_EXEC_ARGS 12

#ifdef TOS_SYSCALL_TRACE
/* Bring-up aid for a new ARM port: a 16-entry ring of trap events, printed
 * by the fault handler when a task dies.  A syscall logs its number; the ARM
 * port logs 0x54 for a tick taken from user mode, 0x48 for a tick nested
 * inside SVCall, and 0x4600|vec for a fault.  The ordering is what separates
 * "this syscall faulted" from "a nested tick switched tasks while SVCall was
 * still active" - a distinction the register dump alone cannot make. */
uint32_t g_sys_trace[16];
uint32_t g_sys_trace_i;

void sys_trace_note(uint32_t v)
{
    g_sys_trace[g_sys_trace_i & 15u] = v;
    g_sys_trace_i++;
}
#endif

/* One argv string.  A single argument cannot be longer than the console line
 * it was typed on, so TTY_LINE_MAX is the only honest bound: at 64 a long
 * "wfile notes.txt <text...>" lost everything past the 63rd character, and
 * the program had no way to tell - the copy reported success on a string it
 * had quietly shortened. */
#define EXEC_ARG_MAX TTY_LINE_MAX

static int copy_user_string(char *dst, uint32_t src, int max)
{
    for (int i = 0; i < max - 1; i++) {
        if (!process_user_ok(src + (uint32_t)i, 1))
            return 0;
        char c = *(const char *)(src + (uint32_t)i);
        dst[i] = c;
        if (!c)
            return 1;
    }
    /* Still no terminator: the string does not fit.  Fail instead of
       truncating - a silently shortened argument looks exactly like a
       program that lost data halfway. */
    dst[max - 1] = '\0';
    return 0;
}

/* Append one path's segments to the normalized buffer.  A segment is
 * consumed in place, so this needs no `tmp` and no per-segment `seg[64]`:
 * the old resolver kept four buffers (cwd, tmp, norm, seg) on every path
 * syscall, which is a lot of the 4 KiB stack on the RP2040.
 *
 * Returns -1 when the result would not fit.  Silently stopping at cap was a
 * real defect (OPEN-ITEMS 59 B): the syscall then acted on a *different*,
 * shorter path - `create("/" + 70 chars)` made a file named its 63-char
 * prefix, and `open`/`stat` answered about the wrong name.  The caller now
 * fails with -1 instead. */
static int path_segments(char *norm, int cap, int *no, const char *src)
{
    int si = 0;

    while (src && src[si]) {
        while (src[si] == '/')
            si++;
        if (!src[si])
            break;

        int start = si;
        while (src[si] && src[si] != '/')
            si++;
        int len = si - start;

        if (len == 1 && src[start] == '.')
            continue;
        if (len == 2 && src[start] == '.' && src[start + 1] == '.') {
            if (*no > 1) {
                int k = *no - 1;
                while (k > 0 && norm[k] != '/')
                    k--;
                *no = k;            /* keep the leading '/' */
            }
            continue;
        }

        /* Room for the separator, the segment and the terminator. */
        if (*no + 1 + len >= cap)
            return -1;
        norm[(*no)++] = '/';
        for (int s = 0; s < len; s++)
            norm[(*no)++] = src[start + s];
    }
    return 0;
}

/* Resolve `in` against the calling task's cwd into an absolute, normalized
 * path written to `out` (outlen bytes, always NUL-terminated).  A leading
 * '/' makes the path absolute (cwd ignored); otherwise it is joined onto the
 * cwd.  '.' and '..' are collapsed, and '..' above the root stays at '/'.
 * Returns -1 when the normalized path does not fit, so no caller can act on
 * a shortened name. */
static int resolve_path(const char *in, char *out, int outlen)
{
    char norm[TOS_PATH_MAX];
    int no = 0;

    if ((!in || in[0] != '/') &&
        path_segments(norm, (int)sizeof(norm), &no, process_cwd_str()) < 0)
        return -1;
    if (path_segments(norm, (int)sizeof(norm), &no, in ? in : "") < 0)
        return -1;

    if (no == 0)
        norm[no++] = '/';
    norm[no] = '\0';

    if (outlen > 0) {
        strncpy(out, norm, (size_t)(outlen - 1));
        out[outlen - 1] = '\0';
    }
    return 0;
}

/* stat() for any path: device directories and device nodes first, then
 * littlefs.  One helper instead of two call sites because SYS_CHDIR asks the
 * same question ("is this a directory?") and must give the same answer - a
 * /dev you can list but not enter is not a directory.
 *
 * A device node reports size 0 and its own type: `ls` then prints "c" and
 * "<dev>" instead of the "0 bytes" a regular file would show. */
static int path_stat(const char *path, uint32_t *size, uint8_t *type)
{
    if (devfs_dir_count(path) >= 0) {
        *size = 0;
        *type = TOS_FTYPE_DIR;
        return 0;
    }
    if (devfs_lookup(path)) {
        *size = 0;
        *type = TOS_FTYPE_CHR;
        return 0;
    }
    return ramdisk_stat(path, size, type);
}

/* Resolve a program name the way open()/stat() resolve paths.  A bare name
 * prefers /bin (the shipped command wins over a same-named file or a
 * left-over shell artifact in the cwd), then falls back to the cwd so a
 * local copy can still be run bare when /bin does not have that name. */
static int resolve_exec_path(const char *name, char *rpath, int cap)
{
    if (resolve_path(name, rpath, cap) < 0)
        return -1;
    if (!strchr(name, '/')) {
        uint32_t size;
        uint8_t type;
        size_t n = strlen(name);
        char alt[TOS_PATH_MAX];

        if (n + 5 < sizeof(alt)) {
            memcpy(alt, "/bin/", 5);
            memcpy(alt + 5, name, n + 1);
            if (path_stat(alt, &size, &type) == 0 &&
                type == TOS_FTYPE_REG) {
                strcpy(rpath, alt);
            } else if (path_stat(rpath, &size, &type) != 0 ||
                       type != TOS_FTYPE_REG) {
                strcpy(rpath, alt);
            }
        }
    }
    return 0;
}

static regs_t *do_exec(regs_t *r, const syscall_t *sc)
{
    /* On the stack: two cores can exec() at once, and this buffer is read
     * all the way through proc_create_claim() (envelope probe, stream load,
     * ramdisk open).  A file-static copy here was the same hazard the
     * list_name_at() comment warns about.  256 B on a kernel stack of at
     * least 8 KiB, with no recursion below this frame. */
    char path[EXEC_ARG_MAX];
    char *argv[MAX_EXEC_ARGS];
    char *argbuf = NULL;            /* argv strings, from the kernel heap */
    int argc = (int)sc->a2;

    if (argc < 0)
        argc = 0;
    if (argc > MAX_EXEC_ARGS)
        argc = MAX_EXEC_ARGS;

    if (!copy_user_string(path, sc->a0, sizeof(path))) {
        plat_frame_set_ret(r, (uint32_t)-1);
        return r;
    }

    /* exec() takes the same paths as open() and stat(): a relative name is
     * joined onto the task's cwd, so `.` and `..` mean what they mean
     * everywhere else.  A bare name (no '/') is looked for in /bin first and
     * then in the current directory - the shipped command wins, while a
     * local program with a name not in /bin still runs bare.  Doing it here
     * gives `run`, script lines and every program that calls exec() the same
     * order. */
    char rpath[TOS_PATH_MAX];
    char exec_path[TOS_PATH_MAX];

    if (resolve_exec_path(path, rpath, (int)sizeof(rpath)) < 0) {
        plat_frame_set_ret(r, (uint32_t)-1);
        return r;
    }
    strcpy(exec_path, rpath);

    /* binfmt: a script/shebang or a registered interpreter artifact is not
     * loaded into the task window itself.  Follow the interpreter chain
     * (bounded so `#!/bin/same-script` cannot loop forever) and launch the
     * final interpreter userland program with the original script path and
     * caller arguments.  The kernel does not execute the script language. */
    char binterp[BINFMT_MAX_DEPTH][TOS_PATH_MAX];
    char barg[BINFMT_MAX_DEPTH][BINFMT_ARG_MAX];
    uint8_t bhas_arg[BINFMT_MAX_DEPTH];
    int bdepth = 0;

    for (;;) {
        struct binfmt_req req;
        int br;

        br = binfmt_probe(rpath, &req);
        if (br < 0) {
            kprintf("exec: '%s': malformed interpreter line\n", rpath);
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        if (br == 0)
            break;
        if (bdepth >= BINFMT_MAX_DEPTH) {
            kprintf("exec: '%s': interpreter nesting too deep\n", rpath);
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        if (resolve_exec_path(req.interp, rpath, (int)sizeof(rpath)) < 0) {
            kprintf("exec: '%s': bad interpreter path\n", req.interp);
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        strcpy(binterp[bdepth], rpath);
        if (req.has_arg)
            strcpy(barg[bdepth], req.arg);
        else
            barg[bdepth][0] = '\0';
        bhas_arg[bdepth] = (uint8_t)(req.has_arg != 0);
        bdepth++;
    }

    int prefix = 0;
    if (bdepth > 0) {
        for (int d = 0; d < bdepth; d++)
            prefix += 1 + (bhas_arg[d] ? 1 : 0);
        prefix += 1;                /* original script path */
    }
    int tail = argc > 1 ? argc - 1 : 0;
    int final_argc = bdepth > 0 ? prefix + tail : argc;
    if (final_argc > MAX_EXEC_ARGS) {
        kprintf("exec: too many arguments for interpreter\n");
        plat_frame_set_ret(r, (uint32_t)-1);
        return r;
    }

    if (argc > 0 && !process_user_ok(sc->a1, (uint32_t)argc * 4)) {
        plat_frame_set_ret(r, (uint32_t)-1);
        return r;
    }

    if (final_argc > 0) {
        /* These strings used to sit in a static 12 x 256-byte array: 3 KiB
         * of .bss held for the whole uptime to serve a window that lasts
         * one exec().  Allocate only the slots actually asked for, from the
         * same arena the loader is about to use. */
        argbuf = kmalloc((size_t)final_argc * EXEC_ARG_MAX);
        if (!argbuf) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
    }

    int ai = 0;
    if (bdepth > 0) {
        /* Outermost interpreter first, then each nested interpreter, then
         * the original script path, then the caller's arguments[1..]. */
        for (int d = bdepth - 1; d >= 0; d--) {
            char *dst = argbuf + (size_t)ai * EXEC_ARG_MAX;
            strcpy(dst, binterp[d]);
            argv[ai++] = dst;
            if (bhas_arg[d]) {
                dst = argbuf + (size_t)ai * EXEC_ARG_MAX;
                strcpy(dst, barg[d]);
                argv[ai++] = dst;
            }
        }
        {
            char *dst = argbuf + (size_t)ai * EXEC_ARG_MAX;
            strcpy(dst, exec_path);
            argv[ai++] = dst;
        }
        const uint32_t *uargv = (const uint32_t *)sc->a1;
        for (int i = 1; i < argc; i++) {
            argv[ai] = argbuf + (size_t)ai * EXEC_ARG_MAX;
            if (!copy_user_string(argv[ai], uargv[i], EXEC_ARG_MAX)) {
                kfree(argbuf);
                plat_frame_set_ret(r, (uint32_t)-1);
                return r;
            }
            ai++;
        }
    } else if (argc > 0) {
        const uint32_t *uargv = (const uint32_t *)sc->a1;
        for (int i = 0; i < argc; i++) {
            argv[i] = argbuf + (size_t)i * EXEC_ARG_MAX;
            if (!copy_user_string(argv[i], uargv[i], EXEC_ARG_MAX)) {
                kfree(argbuf);
                plat_frame_set_ret(r, (uint32_t)-1);
                return r;
            }
        }
    }

    int report = strchr(path, '/') != NULL || bdepth > 0;
    if (!report) {
        uint32_t esize;
        uint8_t etype;

        /* A bare name that resolved to an existing file which is not a
         * loadable image must say so; otherwise a data file shadowing
         * /bin/ls (or a corrupt copy) makes the command look like it
         * succeeded silently.  Missing bare names stay quiet so the shell
         * can continue to the /bin/tools applet fallback. */
        if (path_stat(rpath, &esize, &etype) == 0)
            report = 1;
    }
    int rc = process_exec(r, rpath, argv, final_argc, report);
    /* process_exec() lays the strings out in the new image's initial stack
     * before it returns, so the buffer is dead as soon as it does - on the
     * success path too, where the frame now describes the new program. */
    if (argbuf)
        kfree(argbuf);
    plat_frame_set_ret(r, (uint32_t)rc);
    return r;
}

/* Name of entry `index` in `dir`, for the two readdir syscalls.  /dev and
 * /proc are enumerated from the device table; anything else is littlefs.
 * The root is both, so its device directories ("dev", "proc") come first and
 * the littlefs files follow - that split needs both enumerators, which is
 * why it lives here and not inside either of them.
 *
 * Both enumerators copy into `name` under the filesystem lock; returning a
 * pointer into a shared buffer would let another CPU rewrite it before the
 * caller's copy. */
static int list_name_at(const char *dir, uint32_t index, char *name, int cap)
{
    int dc = devfs_dir_count(dir);

    if (dc >= 0) {
        if ((int)index < dc)
            return devfs_dir_name(dir, index, name, cap);
        if (!strcmp(dir, "/"))
            return ramdisk_list_name("/", index - (uint32_t)dc, name, cap);
        return 0;
    }
    return ramdisk_list_name(dir, index, name, cap);
}

/* Every handler returns the frame to resume: most hand back the one that
 * came in, but a syscall that blocks gives the CPU to another task and
 * returns its frame instead. */
/* §40 probe: what does a write syscall actually ask for and get back? */
volatile uint32_t g_wr_n, g_wr_fd, g_wr_len, g_wr_ret, g_wr_short;
volatile uint32_t g_wr_in_n, g_wr_in_len, g_wr_in_fd;
volatile uint32_t g_wr_long_n, g_wr_long_ret;

static regs_t *dispatch(regs_t *r);

regs_t *syscall_dispatch(regs_t *r)
{
#if defined(__riscv)
    {
        extern void plat_note_syscall(uint32_t nr);
        plat_note_syscall(r->a7);
    }
#endif
#if defined(__riscv) || defined(__arm__)
    /* A fault left no runnable task on this core and the port resumed a
     * Thread-mode trampoline; its SVC is a request to finish the switch, not
     * a syscall and not a kernel-thread block (there is no `current`). */
    if (!process_current_task())
        return process_fault_yield(r);

    /* A kernel thread's SVC is the OSI block/yield/exit, not a user syscall.
     * On rv32 the kernel thread traps with cause ECALL_M and its port routes
     * here first; on arm every SVC lands in this one entry, so the decision
     * has to be made here. */
    if (process_current_is_kernel())
        return process_ktask_syscall(r);
#endif
    /* No-op unless the board has no faulting protection unit (the RP2040):
     * there the guard word under the stack is the only way to notice that a
     * task ran off its bottom, and this is the first point after the fact. */
    if (!process_stack_guard(r))
        return process_suspend(process_exit(r, 139));

    /* Whatever the syscall did - including waiting for a child, for the
       console or for a sleep - this is the last point at which the task's
       kernel stack is still needed, so a stop request lands here. */
    return process_suspend(dispatch(r));
}

static regs_t *dispatch(regs_t *r)
{
    syscall_t sc;
    plat_frame_get_syscall(r, &sc);

#ifdef TOS_SYSCALL_TRACE
    sys_trace_note(sc.nr);
#endif

    switch (sc.nr) {
    case SYS_EXIT:
        return process_exit(r, (int)sc.a0);

#ifdef TOS_KTHREADS
    case SYS_THREAD_CREATE: {
        struct tos_thread_stack st;
        int tid;

        /* Argument 3 is a user pointer so the size travels with the top.  It
         * is read here, during the syscall, and every field is checked by
         * process_thread_create() against the caller's window. */
        if (!process_user_ok(sc.a2, sizeof(st))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        memcpy(&st, (const void *)sc.a2, sizeof(st));
        tid = process_thread_create(sc.a0, sc.a1, st.top, st.size);
        plat_frame_set_ret(r, (uint32_t)tid);
        return r;
    }

    case SYS_THREAD_EXIT:
        return process_thread_exit(r, (int)sc.a0);

    case SYS_THREAD_JOIN:
        return process_thread_join(r, (int)sc.a0, sc.a1);

    case SYS_MUTEX_TRY:
        plat_frame_set_ret(r, (uint32_t)process_mutex_try(sc.a0));
        return r;

    case SYS_MUTEX_UNLOCK:
        plat_frame_set_ret(r, (uint32_t)process_mutex_unlock(sc.a0));
        return r;

    case SYS_MUTEX_LOCK:
        return process_mutex_lock(r, sc.a0);
#endif

    case SYS_REMOTE_TEST: {
        /* C7 shape check over the loopback lower.  The real lower (LP or C6)
         * replaces only mock_lower; the endpoint logic and this syscall stay. */
        plat_frame_set_ret(r, (uint32_t)remote_ep_selftest());
        return r;
    }

    case SYS_PIO: {
        struct pio_req req;
        const uint32_t up = sc.a1;
        int rc = -1;

        if (!process_user_ok(up, sizeof(req)))
            break;
        memcpy(&req, (const void *)up, sizeof(req));
        if (req.buf) {
            uint32_t bytes = (uint32_t)req.len;
            bytes *= (req.op == PIO_LOAD) ? 2u : 4u;
            if (req.len < 0 || !process_user_ok((uint32_t)req.buf, bytes))
                break;
        }
        rc = plat_pio((int)sc.a0, &req, process_current_pid());
        plat_frame_set_ret(r, (uint32_t)rc);
        return r;
    }

    case SYS_SCHEDSTAT: {
#ifdef TOS_KTHREADS
        int rc = process_schedstat(sc.a0);
#else
        int rc = -1;            /* the counters exist only with kthreads */
#endif
        plat_frame_set_ret(r, (uint32_t)rc);
        return r;
    }

    case SYS_WRITE: {
        uint32_t fd = sc.a0, ptr = sc.a1, len = sc.a2;
        extern volatile uint32_t g_wr_n, g_wr_fd, g_wr_len, g_wr_ret,
                                g_wr_short, g_wr_long_n, g_wr_long_ret;
        regs_t *out;

        if (!process_user_ok(ptr, len)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        /* Console, file or pipe: process_write decides, and may block (a
         * full pipe), which is why it hands back a frame. */
        {
            extern volatile uint32_t g_wr_in_n, g_wr_in_len, g_wr_in_fd;

            g_wr_in_n++;
            g_wr_in_len = len;
            g_wr_in_fd = fd;
        }
        out = process_write(r, (int)fd, ptr, len);
        g_wr_n++;
        g_wr_fd = fd;
        g_wr_len = len;
#if defined(__riscv)
        if (out == r) {
            g_wr_ret = out->a0;
            if (out->a0 != len)
                g_wr_short++;
            if (len > 64) {
                g_wr_long_n++;
                g_wr_long_ret = out->a0;
            }
        }
#else
        (void)out;
#endif
        return out;
    }

    case SYS_READ: {
        uint32_t fd = sc.a0, ptr = sc.a1, len = sc.a2;
        if (!process_user_ok(ptr, len)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        return process_read(r, (int)fd, ptr, len);
    }

    case SYS_EXEC:
        return do_exec(r, &sc);

    case SYS_OPEN: {
        char upath[TOS_PATH_MAX];
        if (!copy_user_string(upath, sc.a0, sizeof(upath))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        char path[TOS_PATH_MAX];
        if (resolve_path(upath, path, sizeof(path)) < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)process_fd_open(path));
        return r;
    }

    case SYS_CREATE: {
        char upath[TOS_PATH_MAX];
        if (!copy_user_string(upath, sc.a0, sizeof(upath))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        char path[TOS_PATH_MAX];
        if (resolve_path(upath, path, sizeof(path)) < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)process_fd_create(path));
        return r;
    }

    case SYS_UNLINK: {
        char upath[TOS_PATH_MAX];
        if (!copy_user_string(upath, sc.a0, sizeof(upath))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        char path[TOS_PATH_MAX];
        if (resolve_path(upath, path, sizeof(path)) < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        /* Device nodes and the two device directories are not files.  Refuse
         * explicitly: letting littlefs answer "no such file" for something
         * `ls` just showed is the kind of error that reads as a bug. */
        if (devfs_dir_count(path) >= 0 || devfs_lookup(path)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)ramdisk_unlink(path));
        return r;
    }

    case SYS_MKDIR: {
        char upath[TOS_PATH_MAX];
        char path[TOS_PATH_MAX];

        if (!copy_user_string(upath, sc.a0, sizeof(upath)) ||
            resolve_path(upath, path, sizeof(path)) < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)ramdisk_mkdir(path));
        return r;
    }

    case SYS_RMDIR: {
        char upath[TOS_PATH_MAX];
        char path[TOS_PATH_MAX];
        const char *cwd;
        size_t n;

        if (!copy_user_string(upath, sc.a0, sizeof(upath)) ||
            resolve_path(upath, path, sizeof(path)) < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        /* Device directories/nodes are not files, and removing a directory
         * that is (or contains) the caller's cwd leaves every later relative
         * path dangling. */
        cwd = process_cwd_str();
        n = strlen(path);
        if (devfs_dir_count(path) >= 0 || devfs_lookup(path) ||
            !strcmp(cwd, path) ||
            (strncmp(cwd, path, n) == 0 && cwd[n] == '/')) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)ramdisk_rmdir(path));
        return r;
    }

    case SYS_RENAME: {
        char uold[TOS_PATH_MAX], unew[TOS_PATH_MAX];
        char oldp[TOS_PATH_MAX], newp[TOS_PATH_MAX];
        const char *cwd;
        size_t n;

        if (!copy_user_string(uold, sc.a0, sizeof(uold)) ||
            !copy_user_string(unew, sc.a1, sizeof(unew)) ||
            resolve_path(uold, oldp, sizeof(oldp)) < 0 ||
            resolve_path(unew, newp, sizeof(newp)) < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        if (!strcmp(oldp, "/") || !strcmp(newp, "/") ||
            devfs_dir_count(oldp) >= 0 || devfs_lookup(oldp) ||
            devfs_dir_count(newp) >= 0 || devfs_lookup(newp)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        /* Renaming a directory that contains the caller's cwd would leave
         * the task's cwd naming a path that no longer exists. */
        cwd = process_cwd_str();
        n = strlen(oldp);
        if (!strcmp(cwd, oldp) ||
            (strncmp(cwd, oldp, n) == 0 && cwd[n] == '/')) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)ramdisk_rename(oldp, newp));
        return r;
    }

    case SYS_CLOSE:
        process_fd_close((int)sc.a0);
        plat_frame_set_ret(r, 0);
        return r;

    case SYS_READDIR: {
        uint32_t index = sc.a0, ptr = sc.a1, len = sc.a2;
        char dir[TOS_PATH_MAX];
        char name[TOS_PATH_MAX];
        int n;

        strncpy(dir, process_cwd_str(), sizeof(dir) - 1);
        dir[sizeof(dir) - 1] = '\0';

        n = list_name_at(dir, index, name, (int)sizeof(name));
        if (n <= 0) {
            plat_frame_set_ret(r, 0);
            return r;
        }
        /* A zero-length buffer is a query, not a place to write the NUL.
         * Without this the code below would validate zero bytes and then
         * write ptr[-1] in privileged mode. */
        if (len == 0) {
            plat_frame_set_ret(r, 0);
            return r;
        }
        uint32_t copy = (uint32_t)n + 1;
        if (copy > len)
            copy = len;
        if (!process_user_ok(ptr, copy)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        memcpy((void *)ptr, name, copy);
        ((char *)ptr)[copy - 1] = '\0';
        plat_frame_set_ret(r, copy);
        return r;
    }

    case SYS_READDIR_AT: {
        struct tos_dirent_req req;
        char upath[TOS_PATH_MAX], path[TOS_PATH_MAX], name[TOS_PATH_MAX];
        uint32_t copy;
        int n;

        if (!process_user_ok(sc.a0, sizeof(req))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        memcpy(&req, (void *)sc.a0, sizeof(req));
        if (req.index < 0 || req.cap <= 0 ||
            !copy_user_string(upath, (uint32_t)req.path, sizeof(upath))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        if (resolve_path(upath, path, sizeof(path)) < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        n = list_name_at(path, (uint32_t)req.index, name, (int)sizeof(name));
        if (n <= 0) {
            plat_frame_set_ret(r, 0);
            return r;
        }
        copy = (uint32_t)n + 1;
        if (copy > (uint32_t)req.cap)
            copy = (uint32_t)req.cap;
        if (!process_user_ok((uint32_t)req.name, copy)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        memcpy((void *)req.name, name, copy);
        ((char *)req.name)[copy - 1] = '\0';
        plat_frame_set_ret(r, copy);
        return r;
    }

    case SYS_POLL: {
        uint32_t ptr = sc.a0;
        int nfds = (int)sc.a1;
        struct tos_pollfd *fds = (struct tos_pollfd *)ptr;
        int ready = 0;

        if (nfds < 0 || nfds > 16 ||
            !process_user_ok(ptr, (uint32_t)nfds * sizeof(*fds))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        for (int i = 0; i < nfds; i++) {
            short rev = process_poll(fds[i].fd, fds[i].events);

            fds[i].revents = rev;
            if (rev)
                ready++;
        }
        plat_frame_set_ret(r, (uint32_t)ready);
        return r;
    }

    case SYS_MSG_SEND: {
        uint32_t ptr = sc.a1;
        int dst = (int)sc.a0;
        int len = (int)sc.a2;

        if (len < 0 || len > TOS_MSG_MAX ||
            !process_user_ok(ptr, (uint32_t)len)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)mailbox_send(dst,
            process_current_pid(), (const void *)ptr, len));
        return r;
    }

    case SYS_MSG_RECV: {
        uint32_t ptr = sc.a0;
        int cap = (int)sc.a1;

        if (cap <= 0 || cap > TOS_MSG_MAX ||
            !process_user_ok(ptr, (uint32_t)cap)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)mailbox_recv(
            process_current_pid(), (void *)ptr, cap));
        return r;
    }

    case SYS_STAT: {
        char upath[TOS_PATH_MAX];
        if (!copy_user_string(upath, sc.a0, sizeof(upath))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        char path[TOS_PATH_MAX];
        if (resolve_path(upath, path, sizeof(path)) < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        uint32_t ptr = sc.a1;          /* struct stat * in user space */
        uint32_t size = 0;
        uint8_t  type = 0;
        if (path_stat(path, &size, &type) < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        if (!process_user_ok(ptr, sizeof(struct stat))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        *(uint32_t *)(ptr + offsetof(struct stat, size)) = size;
        *(uint8_t *)(ptr + offsetof(struct stat, type)) = type;
        plat_frame_set_ret(r, 0);
        return r;
    }

    case SYS_MEMINFO: {
        uint32_t ptr = sc.a0;          /* struct meminfo * in user space */
        uint32_t total = heap_arena_bytes();
        uint32_t used  = heap_used_bytes();
        uint32_t free  = total - used;
        uint32_t peak  = heap_peak_bytes();
        /* The whole machine, not just the kernel heap: what the SRAM has,
         * what the kernel image takes, and what is reserved for tasks.  A
         * user asking `free` after being told the chip has 400 KiB deserves
         * the real map rather than the 32 KiB arena. */
        uint32_t ram_total   = PLAT_RAM_TOP - PLAT_RAM_BASE;
        uint32_t kernel_used = (uint32_t)__bss_end - PLAT_KERNEL_BASE;
        uint32_t app_total   = PLAT_APP_MAX - PLAT_APP_BASE;
        /* A board can reserve more than its SRAM claims (the mps2's app
         * range is sized for a 4 MiB part): report zero, not a wrap. */
        uint32_t ram_unused  = (kernel_used + app_total < ram_total)
                               ? ram_total - kernel_used - app_total : 0;
        if (!process_user_ok(ptr, sizeof(struct meminfo))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        *(uint32_t *)(ptr + offsetof(struct meminfo, total)) = total;
        *(uint32_t *)(ptr + offsetof(struct meminfo, used)) = used;
        *(uint32_t *)(ptr + offsetof(struct meminfo, free)) = free;
        *(uint32_t *)(ptr + offsetof(struct meminfo, peak)) = peak;
        *(uint32_t *)(ptr + offsetof(struct meminfo, ram_total)) = ram_total;
        *(uint32_t *)(ptr + offsetof(struct meminfo, kernel_used)) = kernel_used;
        *(uint32_t *)(ptr + offsetof(struct meminfo, app_total)) = app_total;
        *(uint32_t *)(ptr + offsetof(struct meminfo, ram_unused)) = ram_unused;
        plat_frame_set_ret(r, 0);
        return r;
    }

    case SYS_STACKINFO: {
        uint32_t ptr = sc.a0;          /* struct stackarea * in user space */
        struct stackarea s;

        if (!process_user_ok(ptr, sizeof(s)) ||
            process_stack_area_info(&s) != 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        memcpy((void *)ptr, &s, sizeof(s));
        plat_frame_set_ret(r, 0);
        return r;
    }

    case SYS_DF: {
        uint32_t ptr = sc.a0;          /* struct dfinfo * in user space */
        uint32_t total = 0, used = 0;
        ramdisk_df(&total, &used);
        if (!process_user_ok(ptr, sizeof(struct dfinfo))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        *(uint32_t *)(ptr + offsetof(struct dfinfo, total)) = total;
        *(uint32_t *)(ptr + offsetof(struct dfinfo, used)) = used;
        plat_frame_set_ret(r, 0);
        return r;
    }

    case SYS_GETPID:
        plat_frame_set_ret(r, (uint32_t)process_current_pid());
        return r;

    case SYS_SLEEP:
        return process_sleep(r, sc.a0);

    case SYS_UPTIME:
        plat_frame_set_ret(r, plat_uptime_ms());
        return r;

    case SYS_CLOCK: {
        /* struct clockinfo { u64 ns; u32 us; u32 ms; u32 tick_hz; u32 cpus; }
         * - 24 bytes.  Written as 32-bit halves because a 64-bit store on
         * RV32/ARMv6-M is not guaranteed to be a single access, and the
         * scaled values come from here because user programs do not link a
         * 64-bit division helper. */
        uint32_t ptr = sc.a0;
        if (!process_user_ok(ptr, sizeof(struct clockinfo))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        uint64_t ns = plat_now_ns();
        *(uint32_t *)(ptr + offsetof(struct clockinfo, ns)) = (uint32_t)ns;
        *(uint32_t *)(ptr + offsetof(struct clockinfo, ns) + 4) = (uint32_t)(ns >> 32);
        *(uint32_t *)(ptr + offsetof(struct clockinfo, us)) = (uint32_t)(ns / 1000ull);
        *(uint32_t *)(ptr + offsetof(struct clockinfo, ms)) = (uint32_t)(ns / 1000000ull);
        *(uint32_t *)(ptr + offsetof(struct clockinfo, tick_hz)) = plat_tick_hz();
        *(uint32_t *)(ptr + offsetof(struct clockinfo, cpus)) = PLAT_MAX_CPUS;
        plat_frame_set_ret(r, 0);
        return r;
    }

    case SYS_GETCPU:
        plat_frame_set_ret(r, (uint32_t)plat_cpu_id());
        return r;

    case SYS_GPIO:
        plat_frame_set_ret(r, (uint32_t)periph_gpio((int)sc.a0, (int)sc.a1,
                                                    (int)sc.a2));
        return r;

    case SYS_ADC:
        plat_frame_set_ret(r, (uint32_t)periph_adc((int)sc.a0, (int)sc.a1));
        return r;

    case SYS_PWM: {
        int op = (int)sc.a0;

        if (op == PWM_OP_SET) {
            struct tos_pwm_req req;

            if (!process_user_ok(sc.a1, sizeof(req))) {
                plat_frame_set_ret(r, (uint32_t)-1);
                return r;
            }
            memcpy(&req, (const void *)sc.a1, sizeof(req));
            plat_frame_set_ret(r, (uint32_t)periph_pwm(
                                      op, req.gpio, req.freq_hz,
                                      req.duty_permille));
        } else {
            plat_frame_set_ret(r, (uint32_t)periph_pwm(op, (int)sc.a1, 0, 0));
        }
        return r;
    }

    case SYS_UART_WRITE:
        if ((int)sc.a2 < 0 || !process_user_ok(sc.a1, sc.a2)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)periph_uart_write(
                                  (int)sc.a0, (const void *)sc.a1,
                                  (int)sc.a2));
        return r;

    case SYS_UART_READ:
        if ((int)sc.a2 < 0 || !process_user_ok(sc.a1, sc.a2)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)periph_uart_read(
                                  (int)sc.a0, (void *)sc.a1, (int)sc.a2));
        return r;

    case SYS_UART_COUNT:
        plat_frame_set_ret(r, (uint32_t)periph_uart_count());
        return r;

    case SYS_SPI: {
        int op = (int)sc.a0;

        if (op == SPI_OP_COUNT) {
            plat_frame_set_ret(r, (uint32_t)periph_spi_count());
            return r;
        }
        if (op == SPI_OP_XFER) {
            struct tos_spi_req req;

            if (!process_user_ok(sc.a1, sizeof(req))) {
                plat_frame_set_ret(r, (uint32_t)-1);
                return r;
            }
            memcpy(&req, (const void *)sc.a1, sizeof(req));
            if (req.len < 0 ||
                (req.tx && !process_user_ok((uint32_t)req.tx, req.len)) ||
                (req.rx && !process_user_ok((uint32_t)req.rx, req.len))) {
                plat_frame_set_ret(r, (uint32_t)-1);
                return r;
            }
            plat_frame_set_ret(r, (uint32_t)periph_spi_xfer(
                                      req.bus, req.cs_gpio, req.freq_hz,
                                      req.mode, req.tx, req.rx, req.len));
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)-1);
        return r;
    }

    case SYS_I2C: {
        int op = (int)sc.a0;

        if (op == I2C_OP_COUNT) {
            plat_frame_set_ret(r, (uint32_t)periph_i2c_count());
            return r;
        }
        if (op == I2C_OP_XFER) {
            struct tos_i2c_req req;

            if (!process_user_ok(sc.a1, sizeof(req))) {
                plat_frame_set_ret(r, (uint32_t)-1);
                return r;
            }
            memcpy(&req, (const void *)sc.a1, sizeof(req));
            if (req.txlen < 0 || req.rxlen < 0 ||
                (req.tx && !process_user_ok((uint32_t)req.tx, req.txlen)) ||
                (req.rx && !process_user_ok((uint32_t)req.rx, req.rxlen))) {
                plat_frame_set_ret(r, (uint32_t)-1);
                return r;
            }
            plat_frame_set_ret(r, (uint32_t)periph_i2c_xfer(
                                      req.bus, req.addr, req.freq_hz,
                                      req.tx, req.txlen, req.rx, req.rxlen));
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)-1);
        return r;
    }

    case SYS_DMA_MEMCPY:
        if ((int)sc.a2 < 0 ||
            !process_user_ok(sc.a0, sc.a2) ||
            !process_user_ok(sc.a1, sc.a2)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        plat_frame_set_ret(r, (uint32_t)periph_dma_memcpy(
                                  (void *)sc.a0, (const void *)sc.a1,
                                  (int)sc.a2));
        return r;

    case SYS_SBRK:
        plat_frame_set_ret(r, process_sbrk(sc.a0));
        return r;

    case SYS_WAIT:
        return process_wait(r, (int)sc.a0);

    case SYS_YIELD:
        return process_yield(r);

    case SYS_PS:
        plat_frame_set_ret(r, (uint32_t)process_dump());
        return r;

    case SYS_SIGNAL:
        plat_frame_set_ret(r, (uint32_t)process_signal((int)sc.a0, (int)sc.a1));
        return r;

    case SYS_SETPRIO:
        plat_frame_set_ret(r, (uint32_t)process_setprio((int)sc.a0, (int)sc.a1));
        return r;

    case SYS_REBOOT:
        /* Nothing to hand back: the machine starts over from the reset
         * vector, so this frame is abandoned along with the process table.
         * Reaching plat_reboot() from a task is fine - it drops the
         * interrupts and drains the console before touching the reset
         * register, and a reset does not care what the stack looks like. */
        kprintf("\nreboot requested by pid %d\n", process_current_pid());
        plat_reboot();

    case SYS_CHDIR: {
        char upath[TOS_PATH_MAX];
        if (!copy_user_string(upath, sc.a0, sizeof(upath))) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        char path[TOS_PATH_MAX];
        if (resolve_path(upath, path, sizeof(path)) < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        /* The root always exists and is a directory; for anything else ask
         * path_stat, so "/dev" and "/proc" are enterable exactly when they
         * are listable (same helper, same answer). */
        if (path[1] != '\0') {
            uint32_t sz = 0;
            uint8_t  ty = 0;
            if (path_stat(path, &sz, &ty) < 0 || ty != TOS_FTYPE_DIR) {
                plat_frame_set_ret(r, (uint32_t)-1);
                return r;
            }
        }
        process_set_cwd_str(path);
        plat_frame_set_ret(r, 0);
        return r;
    }

    case SYS_GETCWD: {
        uint32_t ptr = sc.a0;
        int len = (int)sc.a1;
        const char *c = process_cwd_str();
        if (len <= 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        uint32_t n = (uint32_t)strlen(c) + 1;
        uint32_t cp = n < (uint32_t)len ? n : (uint32_t)len;
        if (!process_user_ok(ptr, cp)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        memcpy((void *)ptr, c, cp);
        ((char *)ptr)[cp - 1] = '\0';
        plat_frame_set_ret(r, cp);
        return r;
    }

    case SYS_TTYRAW: {
        /* Return the previous mode so a program can restore it exactly
         * rather than assuming cooked. */
        int prev = tty_is_raw();
        tty_set_raw(sc.a0 != 0);
        plat_frame_set_ret(r, (uint32_t)prev);
        return r;
    }

    case SYS_HIST: {
        /* op 0: count.  op 1: copy entry sc.a1 (1 = newest) into sc.a2,
         * NUL terminated, up to the line limit.  The buffer is validated
         * for exactly the bytes we will write, not for a guessed size. */
        char tmp[TTY_LINE_MAX];
        int n;

        if (sc.a0 == 0) {
            plat_frame_set_ret(r, (uint32_t)tty_hist_count());
            return r;
        }
        n = tty_hist_get((int)sc.a1, tmp, (int)sizeof(tmp));
        if (n < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        if (!process_user_ok(sc.a2, (uint32_t)n + 1)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        memcpy((void *)sc.a2, tmp, (size_t)n + 1);
        plat_frame_set_ret(r, (uint32_t)n);
        return r;
    }

    case SYS_PIPE: {
        uint32_t ptr = sc.a0;          /* int fds[2] in user space */
        int fds[2];

        if (!process_user_ok(ptr, 8)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        if (process_pipe(fds) < 0) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        ((uint32_t *)ptr)[0] = (uint32_t)fds[0];
        ((uint32_t *)ptr)[1] = (uint32_t)fds[1];
        plat_frame_set_ret(r, 0);
        return r;
    }

    case SYS_DUP2:
        plat_frame_set_ret(r, (uint32_t)process_dup2((int)sc.a0, (int)sc.a1));
        return r;

    case SYS_DUP:
        plat_frame_set_ret(r, (uint32_t)process_dup((int)sc.a0));
        return r;

    case SYS_LSEEK:
        plat_frame_set_ret(r, (uint32_t)process_lseek((int)sc.a0, (int)sc.a1,
                                                      (int)sc.a2));
        return r;

    case SYS_FSTAT: {
        uint32_t ptr = sc.a1;          /* struct stat * in user space */
        uint32_t size = 0;
        uint8_t  type = 0;

        if (process_fstat((int)sc.a0, &size, &type) < 0 ||
            !process_user_ok(ptr, 8)) {
            plat_frame_set_ret(r, (uint32_t)-1);
            return r;
        }
        *(uint32_t *)ptr = size;
        *((uint8_t *)ptr + 4) = type;
        plat_frame_set_ret(r, 0);
        return r;
    }

    case SYS_IOCTL:
        plat_frame_set_ret(r, (uint32_t)process_ioctl((int)sc.a0, (int)sc.a1,
                                                     (int)sc.a2));
        return r;

    default:
        plat_frame_set_ret(r, (uint32_t)-1);
        return r;
    }
}
