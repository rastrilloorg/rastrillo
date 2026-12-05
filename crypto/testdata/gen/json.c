#include "json.h"

#include <setjmp.h>
#include <stdlib.h>
#include <string.h>

enum { MAX_DEPTH = 32 };

/* Where bad() goes instead of stopping the program, while
 * json_try_parse is reading. Nothing is freed anywhere in this program,
 * so leaving the parser half way has nothing to undo. */
static jmp_buf *on_bad;

typedef struct {
    const uint8_t *text;
    size_t length, at;
    const char *name;
    int depth;
} parser;

static jval *value(parser *in);

__attribute__((noreturn)) static void bad(const parser *in,
                                          const char *why) {
    if (on_bad != NULL)
        longjmp(*on_bad, 1);
    die("%s: not the JSON expected at byte %zu: %s", in->name, in->at, why);
}

static int peek(const parser *in) {
    return in->at < in->length ? in->text[in->at] : -1;
}

static void space(parser *in) {
    for (;;) {
        int c = peek(in);
        if (c != ' ' && c != '\n' && c != '\r' && c != '\t')
            return;
        in->at++;
    }
}

static void literal(parser *in, const char *word) {
    size_t n = strlen(word);
    if (in->length - in->at < n || memcmp(in->text + in->at, word, n) != 0)
        bad(in, "unknown literal");
    in->at += n;
}

static unsigned hex4(parser *in) {
    unsigned v = 0;
    for (int i = 0; i < 4; i++) {
        int c = peek(in);
        unsigned d;
        if (c >= '0' && c <= '9')
            d = (unsigned)(c - '0');
        else if (c >= 'a' && c <= 'f')
            d = (unsigned)(c - 'a' + 10);
        else if (c >= 'A' && c <= 'F')
            d = (unsigned)(c - 'A' + 10);
        else
            bad(in, "bad \\u escape");
        v = v << 4 | d;
        in->at++;
    }
    return v;
}

static size_t utf8(char *out, unsigned cp) {
    if (cp < 0x80) {
        out[0] = (char)cp;
        return 1;
    }
    if (cp < 0x800) {
        out[0] = (char)(0xc0 | cp >> 6);
        out[1] = (char)(0x80 | (cp & 0x3f));
        return 2;
    }
    if (cp < 0x10000) {
        out[0] = (char)(0xe0 | cp >> 12);
        out[1] = (char)(0x80 | (cp >> 6 & 0x3f));
        out[2] = (char)(0x80 | (cp & 0x3f));
        return 3;
    }
    out[0] = (char)(0xf0 | cp >> 18);
    out[1] = (char)(0x80 | (cp >> 12 & 0x3f));
    out[2] = (char)(0x80 | (cp >> 6 & 0x3f));
    out[3] = (char)(0x80 | (cp & 0x3f));
    return 4;
}

/* A string here is a C string afterwards, so an escaped NUL is refused
 * rather than silently ending the value early. */
static size_t escape(parser *in, char *out) {
    int c = peek(in);
    in->at++;
    switch (c) {
    case '"': case '\\': case '/':
        out[0] = (char)c;
        return 1;
    case 'b': out[0] = '\b'; return 1;
    case 'f': out[0] = '\f'; return 1;
    case 'n': out[0] = '\n'; return 1;
    case 'r': out[0] = '\r'; return 1;
    case 't': out[0] = '\t'; return 1;
    case 'u': break;
    default: bad(in, "unknown escape");
    }
    unsigned cp = hex4(in);
    if (cp >= 0xd800 && cp < 0xdc00) {
        if (peek(in) != '\\' || in->at + 1 >= in->length ||
            in->text[in->at + 1] != 'u')
            bad(in, "lone surrogate");
        in->at += 2;
        unsigned low = hex4(in);
        if (low < 0xdc00 || low > 0xdfff)
            bad(in, "bad surrogate pair");
        cp = 0x10000 + ((cp - 0xd800) << 10) + (low - 0xdc00);
    } else if (cp >= 0xdc00 && cp < 0xe000) {
        bad(in, "lone surrogate");
    }
    if (cp == 0)
        bad(in, "NUL in a string");
    return utf8(out, cp);
}

static char *string(parser *in) {
    in->at++; /* the opening quote */
    size_t start = in->at, end = start;
    while (end < in->length && in->text[end] != '"')
        end += in->text[end] == '\\' ? 2 : 1;
    if (end >= in->length)
        bad(in, "unterminated string");
    /* An escape never grows: the longest output, four bytes, comes
     * from twelve bytes of input. */
    char *out = xalloc(end - start + 1);
    size_t n = 0;
    while (in->at < end) {
        int c = in->text[in->at++];
        if (c < 0x20)
            bad(in, "control character in a string");
        if (c == '\\')
            n += escape(in, out + n);
        else
            out[n++] = (char)c;
    }
    if (in->at != end)
        bad(in, "escape runs past the string");
    in->at++; /* the closing quote */
    out[n] = 0;
    return out;
}

static double number(parser *in) {
    size_t start = in->at;
    /* strchr finds the terminator too, so a NUL byte is ruled out first. */
    while (in->at < in->length && in->text[in->at] != 0 &&
           strchr("+-0123456789.eE", in->text[in->at]) != NULL)
        in->at++;
    char *copy = xalloc(in->at - start + 1), *end;
    memcpy(copy, in->text + start, in->at - start);
    double v = strtod(copy, &end);
    if (end == copy || *end != 0)
        bad(in, "bad number");
    return v;
}

static void append(jval *v, const char *key, jval *item) {
    if ((v->count & (v->count + 1)) == 0) { /* 0, 1, 3, 7...: grow */
        size_t room = 2 * (v->count + 1);
        v->items = realloc(v->items, room * sizeof *v->items);
        if (v->type == J_OBJECT)
            v->keys = realloc(v->keys, room * sizeof *v->keys);
        if (v->items == NULL || (v->type == J_OBJECT && v->keys == NULL))
            die("out of memory");
    }
    if (v->type == J_OBJECT)
        v->keys[v->count] = (char *)key;
    v->items[v->count++] = item;
}

static void members(parser *in, jval *v) {
    int close = v->type == J_OBJECT ? '}' : ']';
    in->at++; /* the opening bracket */
    space(in);
    if (peek(in) == close) {
        in->at++;
        return;
    }
    for (;;) {
        char *key = NULL;
        space(in);
        if (v->type == J_OBJECT) {
            if (peek(in) != '"')
                bad(in, "a member needs a name");
            key = string(in);
            if (j_find(v, key) != NULL)
                bad(in, "duplicate member");
            space(in);
            if (peek(in) != ':')
                bad(in, "missing colon");
            in->at++;
        }
        append(v, key, value(in));
        space(in);
        int c = peek(in);
        in->at++;
        if (c == close)
            return;
        if (c != ',')
            bad(in, "missing comma");
    }
}

static jval *value(parser *in) {
    jval *v = xalloc(sizeof *v);
    space(in);
    int c = peek(in);
    if (c == '{' || c == '[') {
        if (++in->depth > MAX_DEPTH)
            bad(in, "nested too deeply");
        v->type = c == '{' ? J_OBJECT : J_ARRAY;
        members(in, v);
        in->depth--;
    } else if (c == '"') {
        v->type = J_STRING;
        v->string = string(in);
    } else if (c == 't' || c == 'f') {
        v->type = J_BOOL;
        v->boolean = c == 't';
        literal(in, c == 't' ? "true" : "false");
    } else if (c == 'n') {
        literal(in, "null");
    } else if (c == '-' || (c >= '0' && c <= '9')) {
        v->type = J_NUMBER;
        v->number = number(in);
    } else {
        bad(in, "unexpected character");
    }
    return v;
}

jval *json_parse(bytes text, const char *name) {
    parser in = {text.p, text.n, 0, name, 0};
    jval *v = value(&in);
    space(&in);
    if (in.at != in.length)
        bad(&in, "text after the value");
    return v;
}

jval *json_try_parse(bytes text) {
    jmp_buf here;
    if (setjmp(here) != 0) {
        on_bad = NULL;
        return NULL;
    }
    on_bad = &here;
    jval *v = json_parse(text, "a document");
    on_bad = NULL;
    return v;
}

const jval *j_find(const jval *object, const char *key) {
    if (object->type != J_OBJECT)
        return NULL;
    for (size_t i = 0; i < object->count; i++)
        if (strcmp(object->keys[i], key) == 0)
            return object->items[i];
    return NULL;
}

jval *j_member(const jval *object, const char *key, const char *where) {
    const jval *v = j_find(object, key);
    if (v == NULL)
        die("%s: no \"%s\" member", where, key);
    return (jval *)v;
}

static const jval *typed(const jval *object, const char *key,
                         const char *where, jtype type) {
    const jval *v = j_member(object, key, where);
    if (v->type != type)
        die("%s: \"%s\" has an unexpected type", where, key);
    return v;
}

const char *j_string(const jval *object, const char *key,
                     const char *where) {
    return typed(object, key, where, J_STRING)->string;
}

bytes j_hex(const jval *object, const char *key, const char *where) {
    return b_hex(j_string(object, key, where), xprintf("%s %s", where, key));
}

long j_int(const jval *object, const char *key, const char *where) {
    double v = typed(object, key, where, J_NUMBER)->number;
    if (v != (double)(long)v)
        die("%s: \"%s\" is not a whole number", where, key);
    return (long)v;
}

int j_bool(const jval *object, const char *key, const char *where) {
    return typed(object, key, where, J_BOOL)->boolean;
}

const jval *j_array(const jval *object, const char *key,
                    const char *where) {
    return typed(object, key, where, J_ARRAY);
}
