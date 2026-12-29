#ifndef RV32C_COMPAT_LIB_H
#define RV32C_COMPAT_LIB_H
#include <stddef.h>
#include <stdint.h>

#define TOS_STACK(bytes)
#define TOS_HEAP(bytes)

int puts(const char *s);
int putchar(int c);
int putint(int v);
int atoi(const char *s);
void exit(int code);
int uptime(void);
int open(const char *path);
int create(const char *path);
int read(int fd, void *buf, int len);
int write(int fd, const void *buf, int len);
int write_all(int fd, const void *buf, int len);
int close(int fd);
long lseek(int fd, long off, int whence);
int unlink(const char *path);
int exec(const char *path, char *const argv[], int argc);
int wait(int pid);
int pipe(int fds[2]);
int dup(int fd);
int dup2(int oldfd, int newfd);
int readdir_index(int idx, char *buf, int len);
int gpio_count(void);
int gpio_mode(int pin, int mode);
int gpio_write(int pin, int value);
int gpio_read(int pin);
int adc_count(void);
int adc_read(int chan);
int pwm_count(void);
int pwm_set(int gpio, int hz, int duty);
int pwm_off(int gpio);
void sleep(int ms);
int yield(void);

#define POLLIN 0x001
struct pollfd {
    int fd;
    short events;
    short revents;
};
int poll(struct pollfd *p, int n, int timeout);

typedef struct tos_stat {
    uint32_t size;
    uint8_t type;
} tos_stat_t;
#define TOS_FTYPE_REG 0
#define TOS_FTYPE_DIR 1
#define TOS_FTYPE_CHR 2
int stat(const char *path, tos_stat_t *st);
#endif
