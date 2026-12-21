/* Makes the results in decompress.bin: runs each case of the file given as the
 * first argument with ZSTD_decompressStream and writes the file with the results
 * of this libzstd to the second argument. decompress_test.go describes the format
 * and does the same calls.
 *
 *     cc -O2 -o decompress decompress.c -lzstd
 *     ./decompress decompress.bin new.bin
 */
#define ZSTD_STATIC_LINKING_ONLY
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <zstd.h>
#include <zstd_errors.h>

static uint8_t *b;
static FILE *out;
static uint64_t H;

static uint64_t number(void)
{
    uint64_t v = 0;
    for (int shift = 0;; shift += 7) {
        uint8_t const c = *b++;
        v |= (uint64_t)(c & 127) << shift;
        if (c < 128) return v;
    }
}

static void putNumber(uint64_t v)
{
    for (; v >= 128; v >>= 7) fputc((int)(v & 127) | 128, out);
    fputc((int)v, out);
}

static uint8_t *string(size_t *n)
{
    uint8_t *s;
    *n = (size_t)number();
    s = b;
    b += *n;
    return s;
}

static void hashNumber(uint64_t v)
{
    for (int i = 0; i < 8; i++, v >>= 8) H = (H ^ (v & 255)) * 1099511628211ULL;
}

static uint64_t hashResult(size_t r)
{
    uint64_t const v = ZSTD_isError(r) ? 1ULL << 63 | ZSTD_getErrorCode(r) : r;
    hashNumber(v);
    return v;
}

static void hashOutput(const uint8_t *p, size_t n)
{
    for (; n >= 8; n -= 8, p += 8) {
        uint64_t v;
        memcpy(&v, p, 8);
        H = (H ^ v) * 1099511628211ULL;
        H ^= H >> 29;
    }
    for (; n; n--, p++) H = (H ^ *p) * 1099511628211ULL;
}

int main(int argc, char **argv)
{
    static struct { uint8_t *p; size_t n; } dicts[100];
    uint8_t *start, *end;
    long size;
    FILE *in = argc == 3 ? fopen(argv[1], "rb") : NULL;
    out = argc == 3 ? fopen(argv[2], "wb") : NULL;
    if (!in || !out) return 1;
    fseek(in, 0, SEEK_END);
    size = ftell(in);
    rewind(in);
    start = b = malloc((size_t)size);
    end = b + size;
    if (fread(b, 1, (size_t)size, in) != (size_t)size) return 1;
    for (int i = 0, n = (int)number(); i < n; i++) dicts[i].p = string(&dicts[i].n);
    fwrite(start, 1, (size_t)(b - start), out);

    while (b < end) {
        ZSTD_DCtx *const c = ZSTD_createDCtx();
        ZSTD_DDict *ddict[2] = {NULL, NULL};
        uint8_t *const caseStart = b, *src;
        int stable = 0, idle = 0, mode, dict = 0, dict2 = 0;
        size_t chunk, outSize, limit, srcSize, avail = 0, pos = 0, total = 0;
        uint64_t calls = 0, last;
        ZSTD_outBuffer o;
        H = 14695981039346656037ULL;
        for (int i = (int)number(); i; i--) {
            int const key = (int)number(), value = (int)number();
            hashResult(ZSTD_DCtx_setParameter(c, key, value));
        }
        ZSTD_DCtx_getParameter(c, ZSTD_d_stableOutBuffer, &stable);
        mode = (int)number();
        if (mode) dict = (int)number();
        if (mode == 4) dict2 = (int)number();
        chunk = number(), outSize = number(), limit = number();
        src = string(&srcSize);
        fwrite(caseStart, 1, (size_t)(b - caseStart), out);
        number(), number(), number(), number(); /* the old results */

        if (mode == 1) hashResult(ZSTD_DCtx_loadDictionary(c, dicts[dict].p, dicts[dict].n));
        if (mode == 2 || mode == 4) {
            ddict[0] = ZSTD_createDDict(dicts[dict].p, dicts[dict].n);
            hashNumber(ddict[0] != NULL);
            if (ddict[0]) {
                hashNumber(ZSTD_getDictID_fromDDict(ddict[0]));
                hashResult(ZSTD_DCtx_refDDict(c, ddict[0]));
            }
        }
        if (mode == 4) {
            ddict[1] = ZSTD_createDDict(dicts[dict2].p, dicts[dict2].n);
            hashNumber(ddict[1] != NULL);
            if (ddict[1]) hashResult(ZSTD_DCtx_refDDict(c, ddict[1]));
        }
        if (mode == 3) hashResult(ZSTD_DCtx_refPrefix(c, dicts[dict].p, dicts[dict].n));

        o.dst = malloc(outSize), o.size = outSize, o.pos = 0;
        for (;;) {
            ZSTD_inBuffer i;
            size_t opos, r;
            avail += chunk;
            if (!chunk || avail > srcSize) avail = srcSize;
            i.src = src, i.size = avail, i.pos = pos;
            if (!stable || o.pos == o.size) o.pos = 0;
            opos = o.pos;
            r = ZSTD_decompressStream(c, &o, &i);
            calls++;
            last = hashResult(r);
            if (ZSTD_isError(r)) break;
            hashNumber(i.pos);
            hashNumber(o.pos);
            hashOutput((uint8_t *)o.dst + opos, o.pos - opos);
            total += o.pos - opos;
            if (i.pos != pos || o.pos != opos) idle = 0;
            else if (avail == srcSize && ++idle > 20) break;
            pos = i.pos;
            if (total > limit || (r == 0 && pos == srcSize)) break;
        }
        putNumber(last), putNumber(calls), putNumber(total), putNumber(H);
        free(o.dst);
        ZSTD_freeDCtx(c);
        ZSTD_freeDDict(ddict[0]);
        ZSTD_freeDDict(ddict[1]);
    }
    return fclose(out) != 0;
}
