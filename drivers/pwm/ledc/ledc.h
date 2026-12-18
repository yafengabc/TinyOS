#ifndef TINYOS_DRIVERS_PWM_LEDC_H
#define TINYOS_DRIVERS_PWM_LEDC_H

#include "types.h"

/* Chip backend description for the shared LEDC PWM driver.
 *
 * The three ESP32 ports use the LEDC block: channels driven by timers, a
 * 18-bit divider with 8 fractional bits, and the same channel/timer stride.
 * What differs is the block base, the channel count, the resolution/duty
 * widths and the timer register bit layout, plus the clock/reset tree.  The
 * chip backend (drivers/pwm/esp32cN/ledc_hw.c) fills this in; board pin
 * policy stays in board/<board>/board_internal.h (TOS_PWM_PIN_OK). */
typedef struct {
    uint32_t base;               /* LEDC block base */
    uint32_t conf_off;           /* LEDC_CONF offset from base */
    uint32_t channels;           /* 6 on C3/C6, 8 on P4 */
    uint32_t max_res;            /* 14 on C3, 20 on C6/P4 */
    uint32_t timer_res_m;        /* DUTY_RES field mask */
    uint32_t timer_div_shift;    /* CLK_DIV field shift */
    uint32_t timer_rst_mask;     /* TIMER_RST bit */
    uint32_t timer_para_up_mask; /* TIMER_PARA_UP bit */
    uint32_t sig_ls0;            /* LEDC_LS_SIG_OUT0 matrix index */
    uint32_t (*src_hz)(void);    /* timer source clock */
    void (*init_hw)(void);       /* one-time clock/reset bring-up */
} ledc_hw_t;

const ledc_hw_t *plat_ledc_hw(void);

#endif
