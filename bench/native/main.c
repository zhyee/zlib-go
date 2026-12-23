/* Standalone zlib 1.4 worker, built from source by bench/run.py. */
#ifdef __APPLE__
#define _DARWIN_C_SOURCE
#else
#define _POSIX_C_SOURCE 200809L
#endif
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/resource.h>
#include <time.h>
#include "zlib.h"

#define CHECK(expr) do { if (!(expr)) { \
    fprintf(stderr, "benchmark failed at line %d: %s\n", __LINE__, #expr); \
    exit(1); } } while (0)

static z_stream stream;
static int encode, level, reuse;
static Bytef *src, *dst;
static uInt in_size, capacity;
static uint64_t requested, calls;

static uint64_t now_ns(void) {
    struct timespec ts;
    CHECK(clock_gettime(CLOCK_MONOTONIC, &ts) == 0);
    return (uint64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
}

/* Install counters only in the separate allocation probe. */
static voidpf count_alloc(voidpf ctx, uInt n, uInt size) {
    (void)ctx;
    requested += (uint64_t)n * size;
    calls++;
    return malloc((size_t)n * size);
}

static void count_free(voidpf ctx, voidpf p) {
    (void)ctx;
    free(p);
}

static void init(int track) {
    memset(&stream, 0, sizeof(stream));
    if (track) {
        stream.zalloc = count_alloc;
        stream.zfree = count_free;
    }
    int ret = encode ? deflateInit(&stream, level) : inflateInit(&stream);
    CHECK(ret == Z_OK);
}

static void finish(void) {
    int ret = encode ? deflateEnd(&stream) : inflateEnd(&stream);
    CHECK(ret == Z_OK);
}

static uInt run(int track) {
    if (reuse) {
        int ret = encode ? deflateReset(&stream) : inflateReset(&stream);
        CHECK(ret == Z_OK);
    } else {
        init(track);
    }
    stream.next_in = src;
    stream.avail_in = in_size;
    stream.next_out = dst;
    stream.avail_out = capacity;
    int ret = encode ? deflate(&stream, Z_FINISH) : inflate(&stream, Z_FINISH);
    CHECK(ret == Z_STREAM_END && stream.avail_in == 0);
    uInt used = capacity - stream.avail_out;
    if (!reuse) finish();
    return used;
}

int main(int argc, char **argv) {
    CHECK(argc == 10 && !strcmp(zlibVersion(), "1.4"));
    encode = !strcmp(argv[2], "encode");
    level = atoi(argv[3]);
    reuse = !strcmp(argv[4], "reset");
    capacity = (uInt)atoi(argv[5]);
    FILE *f = fopen(argv[6], "rb");
    CHECK(f && fseek(f, 0, SEEK_END) == 0);
    long len = ftell(f);
    CHECK(len > 0 && len <= UINT32_MAX);
    in_size = (uInt)len;
    rewind(f);
    src = malloc(in_size);
    dst = malloc(capacity);
    CHECK(src && dst && fread(src, 1, in_size, f) == in_size);
    fclose(f);
    memset(dst, 0x55, capacity);
    uint64_t target = (uint64_t)atoi(argv[8]) * 1000000;
    int rounds = atoi(argv[9]);

    if (reuse) init(1);
    uInt size = run(1);
    struct rusage usage;
    CHECK(getrusage(RUSAGE_SELF, &usage) == 0);
    long long rss = usage.ru_maxrss;
#ifdef __linux__
    rss *= 1024;
#endif
    requested = calls = 0;
    CHECK(run(1) == size);
    if (reuse) {
        finish();
        init(0);
    }
    int batch = 1;
    while (1) {
        uint64_t start = now_ns();
        for (int j = 0; j < batch; j++) run(0);
        if (now_ns() - start >= 1000000 || batch >= 65536) break;
        batch *= 2;
    }
    for (int i = 0; i < rounds; i++) {
        uint64_t elapsed = 0, start = now_ns();
        int ops = 0;
        while (elapsed < target) {
            for (int j = 0; j < batch; j++) CHECK(run(0) == size);
            ops += batch;
            elapsed = now_ns() - start;
        }
        printf("%d %llu %u %llu %llu %lld\n", ops, (unsigned long long)elapsed, size,
               (unsigned long long)requested * ops, (unsigned long long)calls * ops, rss);
    }
    if (reuse) finish();
    f = fopen(argv[7], "wb");
    CHECK(f && fwrite(dst, 1, size, f) == size && fclose(f) == 0);
    free(src);
    free(dst);
    return 0;
}
