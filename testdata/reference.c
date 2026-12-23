/* Optional interoperability test driver. Build with the upstream 1.4 sources. */
#include "zlib.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static unsigned char input[1024 * 1024], output[2 * 1024 * 1024];

/* steps windowBits in,out,flush [...] cycles through the supplied buffers.
 * Each record is four little-endian words followed by the actual output.
 * Keep all input, accounting and stop decisions independent of the Go port. */
static void word(unsigned v) {
    for (int i = 0; i < 4; i++, v >>= 8) putchar(v & 255);
}

static int steps(int argc, char **argv) {
    struct buffers { unsigned in, out; int flush; } plan[32];
    int count = argc - 3;
    if (count < 1 || count > 32) return 2;
    for (int i = 0; i < count; i++) {
        struct buffers *p = plan + i;
        if (sscanf(argv[3+i], "%u,%u,%d", &p->in, &p->out, &p->flush) != 3 ||
            p->out > sizeof(output) || (p->flush != Z_BLOCK && p->flush != Z_NO_FLUSH))
            return 2;
    }
    size_t len = fread(input, 1, sizeof(input), stdin);
    if (ferror(stdin) || !feof(stdin)) return 4;
    z_stream s = {0};
    if (inflateInit2(&s, -15) != Z_OK) return 3;
    if (inflateReset2(&s, -atoi(argv[2])) != Z_OK) return 3;
    int idle = 0;
    for (int i = 0; ; i = (i + 1) % count) {
        struct buffers p = plan[i];
        size_t left = len - s.total_in;
        unsigned have = left < p.in ? (unsigned)left : p.in;
        s.next_in = input + s.total_in;
        s.avail_in = have;
        s.next_out = output;
        s.avail_out = p.out;
        int ret = inflate(&s, p.flush);
        unsigned used = have - s.avail_in, made = p.out - s.avail_out;
        word(used);
        word(made);
        word(s.data_type);
        word((unsigned)ret);
        if (fwrite(output, 1, made, stdout) != made) return 8;
        if (ret != Z_OK && ret != Z_BUF_ERROR) break;
        if (ret == Z_BUF_ERROR && ++idle == count) break;
        if (ret == Z_OK) idle = 0;
    }
    return inflateEnd(&s) == Z_OK && !ferror(stdout) ? 0 : 9;
}

int main(int argc, char **argv) {
    z_stream s = {0};
    if (strcmp(zlibVersion(), "1.4")) return 2;
    if (argc >= 2 && !strcmp(argv[1], "steps")) return steps(argc, argv);
    if (argc != 7) return 2;
    int encode = !strcmp(argv[1], "encode");
    int level = atoi(argv[2]), bits = atoi(argv[3]), mem = atoi(argv[4]);
    int strategy = atoi(argv[5]);
    const Bytef *dict = (const Bytef *)argv[6];
    uInt len = (uInt)strlen(argv[6]);
    int ret = encode ? deflateInit2(&s, level, Z_DEFLATED, bits, mem, strategy)
                     : inflateInit2(&s, bits);
    if (ret != Z_OK) return 3;
    s.next_in = input;
    s.avail_in = (uInt)fread(input, 1, sizeof(input), stdin);
    if (ferror(stdin) || !feof(stdin)) return 4;
    s.next_out = output;
    s.avail_out = sizeof(output);
    if (encode) {
        if (len && deflateSetDictionary(&s, dict, len) != Z_OK) return 5;
        ret = deflate(&s, Z_FINISH);
        deflateEnd(&s);
    } else {
        if (bits < 0 && len && inflateSetDictionary(&s, dict, len) != Z_OK) return 6;
        ret = inflate(&s, Z_FINISH);
        if (ret == Z_NEED_DICT && inflateSetDictionary(&s, dict, len) == Z_OK)
            ret = inflate(&s, Z_FINISH);
        if (ret != Z_STREAM_END && s.msg) fprintf(stderr, "%s\n", s.msg);
        inflateEnd(&s);
    }
    if (ret != Z_STREAM_END || s.avail_in) return 7;
    return fwrite(output, 1, s.total_out, stdout) == s.total_out ? 0 : 8;
}
