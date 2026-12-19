#!/bin/sh
# selftest.sh shows the two things the generator's output rests on:
#
#   1. Every published value it reproduces can stop it. "gen -plant N"
#      flips one bit of published value N as it is read, and the run
#      must then stop at comparison N with a MISMATCH. This is tried for
#      every N, so no comparison is one that cannot fail.
#   2. Every changed input stops it. Each pinned file in turn is given
#      one more byte, and then one changed byte, and the run must stop
#      at that file's SHA-256 before anything is read from it.
#
# A planted run can never write: gen refuses -out together with -plant.
#
#   selftest.sh GEN INPUTS SCRATCH    (run.sh selftest supplies them)
set -eu

gen=$1
inputs=$2
scratch=$3

fail() {
    echo "selftest: FAIL: $*" >&2
    exit 1
}

# A clean run must pass, and it says how many published values there are.
"$gen" -inputs "$inputs" >"$scratch/clean.out" ||
    fail "the generator does not pass on the pinned inputs"
total=$(sed -n \
    's/^gen: \([0-9][0-9]*\) published values reproduced from.*/\1/p' \
    "$scratch/clean.out")
[ -n "$total" ] && [ "$total" -gt 0 ] || fail "no count of published values"

n=0
while [ "$n" -lt "$total" ]; do
    if "$gen" -inputs "$inputs" -plant "$n" \
        >"$scratch/plant.out" 2>"$scratch/plant.err"; then
        fail "-plant $n: the generator passed"
    fi
    [ ! -s "$scratch/plant.out" ] ||
        fail "-plant $n: the generator reported something as done"
    line=$(grep "^gen: check $n: .*: MISMATCH\$" "$scratch/plant.err") ||
        fail "-plant $n: no MISMATCH at check $n: $(cat "$scratch/plant.err")"
    echo "ok   ${line#gen: }"
    n=$((n + 1))
done

# One past the last value there is nothing to plant in, and that is a
# failure too: a wrong N must never read as a pass.
if "$gen" -inputs "$inputs" -plant "$total" 2>"$scratch/plant.err"; then
    fail "-plant $total, past the last value: the generator passed"
fi
grep -q "nothing to plant in" "$scratch/plant.err" ||
    fail "-plant $total: not refused as past the last value"

if "$gen" -inputs "$inputs" -plant 0 -out "$scratch/planted.json" \
    2>/dev/null || [ -e "$scratch/planted.json" ]; then
    fail "-plant with -out was not refused"
fi

# refused_by_hash NAME HOW: the copy of NAME in $scratch/changed differs
# from the pinned file, and the run must stop on exactly that.
refused_by_hash() {
    if "$gen" -inputs "$scratch/changed" \
        >"$scratch/hash.out" 2>"$scratch/hash.err"; then
        fail "$1, $2: the generator passed"
    fi
    [ ! -s "$scratch/hash.out" ] || fail "$1, $2: something was reported"
    grep -q "^gen: input $1: its SHA-256 is\$" "$scratch/hash.err" ||
        fail "$1, $2: not refused by its hash: $(cat "$scratch/hash.err")"
    echo "ok   input $1: $2: refused by its SHA-256"
}

names=$("$gen" -pins | cut -d' ' -f1)
changed=0
for name in $names; do
    rm -rf "$scratch/changed"
    mkdir "$scratch/changed"
    for other in $names; do
        [ "$other" = "$name" ] || ln -s "$inputs/$other" "$scratch/changed/"
    done

    cp "$inputs/$name" "$scratch/changed/$name"
    printf ' ' >>"$scratch/changed/$name"
    refused_by_hash "$name" "one byte appended"

    cp "$inputs/$name" "$scratch/changed/$name"
    middle=$(($(wc -c <"$inputs/$name") / 2))
    old=$(dd if="$inputs/$name" bs=1 skip="$middle" count=1 2>/dev/null)
    new=0
    [ "$old" != 0 ] || new=1
    printf '%s' "$new" |
        dd of="$scratch/changed/$name" bs=1 seek="$middle" conv=notrunc \
            2>/dev/null
    refused_by_hash "$name" "byte $middle changed from '$old' to '$new'"
    changed=$((changed + 2))
done

echo "selftest: $total planted mismatches and $changed changed inputs" \
    "each stopped the generator"
