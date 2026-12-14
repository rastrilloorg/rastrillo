#include <string.h>

#include "emit.h"

enum { MAX_NEST = 8 };

struct writer {
    FILE *out;
    int depth;
    struct {
        char close;
        int members;
    } open[MAX_NEST];
};

writer *w_new(FILE *out) {
    writer *w = xalloc(sizeof *w);
    w->out = out;
    return w;
}

/* member starts the next member: the comma after the one before it,
 * the indent, and the name when inside an object. */
static void member(writer *w, const char *key) {
    if (w->depth > 0) {
        int in_object = w->open[w->depth - 1].close == '}';
        if (in_object != (key != NULL))
            die("writer: a name is for an object's member, and only that");
        if (w->open[w->depth - 1].members++ > 0)
            fputc(',', w->out);
        fprintf(w->out, "\n%*s", 2 * w->depth, "");
    }
    if (key != NULL)
        fprintf(w->out, "\"%s\": ", key);
}

void w_begin(writer *w, const char *key, char bracket) {
    if (w->depth == MAX_NEST || (bracket != '{' && bracket != '['))
        die("writer: cannot open %c at depth %d", bracket, w->depth);
    member(w, key);
    fputc(bracket, w->out);
    w->open[w->depth].close = bracket == '{' ? '}' : ']';
    w->open[w->depth].members = 0;
    w->depth++;
}

void w_end(writer *w) {
    if (w->depth == 0)
        die("writer: nothing to close");
    w->depth--;
    if (w->open[w->depth].members > 0)
        fprintf(w->out, "\n%*s", 2 * w->depth, "");
    fputc(w->open[w->depth].close, w->out);
}

/* Text is printable ASCII and nothing else, so the only escapes are the
 * quote and the backslash, and no reader can disagree about a byte. */
void w_bytes_text(writer *w, const char *key, bytes value) {
    member(w, key);
    fputc('"', w->out);
    for (size_t i = 0; i < value.n; i++) {
        uint8_t c = value.p[i];
        if (c < 0x20 || c > 0x7e)
            die("writer: byte %02x in the text of \"%s\"", c,
                key ? key : "an item");
        if (c == '"' || c == '\\')
            fputc('\\', w->out);
        fputc(c, w->out);
    }
    fputc('"', w->out);
}

void w_text(writer *w, const char *key, const char *value) {
    w_bytes_text(w, key, b_str(value));
}

/* A keypair document that must be refused may hold what text here may
 * not: a line break, a tab, a NUL, a byte order mark. Each is written
 * as its JSON escape, and the document's bytes are the UTF-8 of the
 * string a reader gets back. Nothing else outside printable ASCII has
 * an escape here, so no byte can be written two ways. */
void w_document(writer *w, const char *key, bytes value) {
    static const uint8_t mark[] = {0xef, 0xbb, 0xbf};
    member(w, key);
    fputc('"', w->out);
    for (size_t i = 0; i < value.n; i++) {
        uint8_t c = value.p[i];
        if (c == '\n')
            fputs("\\n", w->out);
        else if (c == '\r')
            fputs("\\r", w->out);
        else if (c == '\t')
            fputs("\\t", w->out);
        else if (c == 0)
            fputs("\\u0000", w->out);
        else if (value.n - i >= sizeof mark &&
                 memcmp(value.p + i, mark, sizeof mark) == 0) {
            fputs("\\ufeff", w->out);
            i += sizeof mark - 1;
        } else if (c < 0x20 || c > 0x7e)
            die("writer: byte %02x in the document of \"%s\"", c,
                key ? key : "an item");
        else {
            if (c == '"' || c == '\\')
                fputc('\\', w->out);
            fputc(c, w->out);
        }
    }
    fputc('"', w->out);
}

/* A string already written as JSON, for the few that need a \u escape. */
void w_literal(writer *w, const char *key, const char *json_string) {
    size_t n = strlen(json_string);
    if (n < 2 || json_string[0] != '"' || json_string[n - 1] != '"')
        die("writer: not a JSON string: %s", json_string);
    member(w, key);
    fputs(json_string, w->out);
}

void w_hex(writer *w, const char *key, bytes value) {
    member(w, key);
    fprintf(w->out, "\"%s\"", hex_of(value));
}

void w_int(writer *w, const char *key, long value) {
    member(w, key);
    fprintf(w->out, "%ld", value);
}

void w_true(writer *w, const char *key) {
    member(w, key);
    fputs("true", w->out);
}

void w_finish(writer *w) {
    if (w->depth != 0)
        die("writer: %d values left open", w->depth);
    fputc('\n', w->out);
    if (ferror(w->out))
        die("writer: cannot write");
}
