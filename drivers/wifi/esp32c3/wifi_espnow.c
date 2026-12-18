/* Minimal ESP-NOW layer for the ESP32-C3 WiFi stack.
 *
 * This is the measurement/prototype build: it initialises ESP-NOW on the
 * already-started station interface, registers a broadcast peer on channel 1
 * and sends one short frame so the host log proves init + TX callback work.
 * No IPv4/DHCP/net task and no WPA2 association are needed for this path.
 *
 * The prebuilt libespnow.a is Espressif's matching release/v5.4 blob; the
 * other WiFi libraries in this directory are the same ABI family.
 */
#include "types.h"
#include "platform.h"
#include "console.h"
#include "string.h"

#ifdef TOS_ESP_NOW

typedef enum {
    ESP_NOW_SEND_SUCCESS = 0,
    ESP_NOW_SEND_FAIL = 1,
} esp_now_send_status_t;

typedef struct {
    uint8_t peer_addr[6];
    uint8_t lmk[16];
    uint8_t channel;
    int ifidx;
    uint8_t encrypt;
    void *priv;
} esp_now_peer_info_t;

typedef struct {
    uint8_t *src_addr;
    uint8_t *des_addr;
    void *rx_ctrl;
} esp_now_recv_info_t;

typedef void (*esp_now_recv_cb_t)(const esp_now_recv_info_t *info,
                                  const uint8_t *data, int len);
typedef void (*esp_now_send_cb_t)(const uint8_t *mac_addr,
                                  esp_now_send_status_t status);

extern int esp_now_init(void);
extern int esp_now_deinit(void);
extern int esp_now_register_recv_cb(esp_now_recv_cb_t cb);
extern int esp_now_register_send_cb(esp_now_send_cb_t cb);
extern int esp_now_add_peer(const esp_now_peer_info_t *peer);
extern int esp_now_send(const uint8_t *peer_addr, const uint8_t *data,
                        unsigned len);
extern int esp_wifi_set_channel(uint8_t primary, int second);
extern int esp_wifi_get_macaddr_internal(int ifx, uint8_t *mac);

static void espnow_send_cb(const uint8_t *mac, esp_now_send_status_t status)
{
    kprintf("[espnow] tx %02x:%02x:%02x:%02x:%02x:%02x status=%d\n",
            mac[0], mac[1], mac[2], mac[3], mac[4], mac[5], (int)status);
}

static void espnow_recv_cb(const esp_now_recv_info_t *info,
                           const uint8_t *data, int len)
{
    const uint8_t *src = info ? info->src_addr : 0;

    if (!src)
        return;
    kprintf("[espnow] rx %02x:%02x:%02x:%02x:%02x:%02x len=%d\n",
            src[0], src[1], src[2], src[3], src[4], src[5], len);
    (void)data;
}

void wifi_espnow_start(void)
{
    static const uint8_t bcast[6] = {0xff, 0xff, 0xff, 0xff, 0xff, 0xff};
    static const char msg[] = "tinyos-espnow";
    esp_now_peer_info_t peer;
    uint8_t mac[6];
    int rc;

    esp_wifi_get_macaddr_internal(0, mac);
    kprintf("[espnow] mac %02x:%02x:%02x:%02x:%02x:%02x\n",
            mac[0], mac[1], mac[2], mac[3], mac[4], mac[5]);

    rc = esp_wifi_set_channel(1, 0);
    kprintf("[espnow] channel rc=%d\n", rc);

    rc = esp_now_init();
    kprintf("[espnow] init rc=%d\n", rc);
    if (rc != 0)
        return;

    esp_now_register_send_cb(espnow_send_cb);
    esp_now_register_recv_cb(espnow_recv_cb);

    memset(&peer, 0, sizeof(peer));
    memcpy(peer.peer_addr, bcast, 6);
    peer.channel = 1;
    peer.ifidx = 0;             /* WIFI_IF_STA */
    rc = esp_now_add_peer(&peer);
    kprintf("[espnow] add_peer rc=%d\n", rc);

    rc = esp_now_send(bcast, (const uint8_t *)msg, sizeof(msg) - 1);
    kprintf("[espnow] send rc=%d\n", rc);
}

#endif /* TOS_ESP_NOW */
