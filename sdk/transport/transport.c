// libcurl's variadic options and streaming callbacks stay on this side of the ABI.
// Blood leases each handle exclusively. Reset clears request pointers but retains connections.
#include <curl/curl.h>
#if LIBCURL_VERSION_NUM < 0x080e00
#error "aws.curl requires libcurl 8.14.0 or newer"
#endif
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

struct buffer { unsigned char *data; size_t used, cap, limit; };
struct handle { CURL *easy; struct buffer body; };

static size_t append(char *src, size_t size, size_t count, void *ctx) {
    struct buffer *b = ctx;
    if (!size || count > (b->limit - b->used) / size) return 0;
    size_t n = count * size, need = b->used + n;
    if (need > b->cap) {
        size_t cap = need <= b->limit / 2 ? need * 2 : need;
        void *next = realloc(b->data, cap);
        if (!next) return 0;
        b->data = next;
        b->cap = cap;
    }
    if (n) memcpy(b->data + b->used, src, n);
    b->used = need;
    return n;
}

uint64_t blood_aws_curl_version(void) {
    return curl_version_info(CURLVERSION_FIRST)->version_num;
}

uint64_t blood_aws_open(void) {
    struct handle *h = calloc(1, sizeof *h);
    if (!h) return 0;
    h->easy = curl_easy_init();
    if (!h->easy) { free(h); return 0; }
    return (uintptr_t)h;
}

void blood_aws_close(uint64_t id) {
    struct handle *h = (void *)(uintptr_t)id;
    curl_easy_cleanup(h->easy);
    free(h->body.data);
    free(h);
}

void blood_aws_body(uint64_t id, unsigned char *out, size_t len) {
    struct handle *h = (void *)(uintptr_t)id;
    if (len && len == h->body.used) memcpy(out, h->body.data, len);
    free(h->body.data);
    h->body = (struct buffer){0};
}

#define SET(k, v) do { rc = curl_easy_setopt(h->easy, CURLOPT_##k, (v)); if (rc) goto done; } while (0)

uint64_t blood_aws_perform(uint64_t id, const char *url, const char *method,
    const char *scope, const char *key, const char *secret, size_t secret_len,
    const char *fields, size_t fields_len, const unsigned char *body, size_t len,
    const char *ca_bundle, uint64_t connect_ms, uint64_t timeout_ms, uint64_t limit, unsigned char *headers, size_t cap,
    uint64_t *header_len, uint64_t *body_len, uint64_t *status) {
    struct handle *h = (void *)(uintptr_t)id;
    struct buffer head = {headers, 0, cap, cap};
    struct curl_slist *list = NULL;
    CURLU *target = NULL;
    CURLcode rc = CURLE_BAD_FUNCTION_ARGUMENT;
    long code = 0;
    if (!secret_len || secret[secret_len - 1] != 0 || (*scope && secret_len == 1))
        goto done;
    h->body.limit = limit;
    // NUL-delimited header lines validated by Blood.
    while (fields_len) {
        const char *end = memchr(fields, 0, fields_len);
        if (!end) goto done;
        struct curl_slist *next = curl_slist_append(list, fields);
        if (!next) { rc = CURLE_OUT_OF_MEMORY; goto done; }
        list = next;
        fields_len -= (size_t)(end - fields) + 1;
        fields = end + 1;
    }
    // Preserve literal S3 dot segments at parse time. Keep the path
    // identical to the target used for signing.
    target = curl_url();
    if (!target) { rc = CURLE_OUT_OF_MEMORY; goto done; }
    if (curl_url_set(target, CURLUPART_URL, url, CURLU_PATH_AS_IS)) {
        rc = CURLE_URL_MALFORMAT;
        goto done;
    }
    SET(CURLU, target);
    SET(NOPROXY, "*");
    if (*ca_bundle) SET(CAINFO, ca_bundle);
    SET(HTTP_VERSION, (long)CURL_HTTP_VERSION_1_1);
    SET(NOSIGNAL, 1L);
    SET(FOLLOWLOCATION, 0L);
    SET(CONNECTTIMEOUT_MS, (long)connect_ms);
    SET(TIMEOUT_MS, (long)timeout_ms);
    SET(WRITEFUNCTION, append);
    SET(WRITEDATA, &h->body);
    SET(HEADERFUNCTION, append);
    SET(HEADERDATA, &head);
    if (*scope) {
        SET(AWS_SIGV4, scope);
        SET(USERNAME, key);
        SET(PASSWORD, secret);
    }
    SET(CUSTOMREQUEST, method);
    if (!strcmp(method, "HEAD")) SET(NOBODY, 1L);
    else if (len || !strcmp(method, "POST") || !strcmp(method, "PUT")) {
        SET(POSTFIELDSIZE_LARGE, (curl_off_t)len);
        SET(POSTFIELDS, len ? (const char *)body : "");
    }
    SET(HTTPHEADER, list);
    rc = curl_easy_perform(h->easy);
    if (!rc) rc = curl_easy_getinfo(h->easy, CURLINFO_RESPONSE_CODE, &code);
done:
    *status = (uint64_t)code;
    *header_len = head.used;
    *body_len = h->body.used;
    if (rc) blood_aws_body(id, NULL, 0);
    curl_easy_reset(h->easy);
    curl_url_cleanup(target);
    curl_slist_free_all(list);
    return rc;
}
