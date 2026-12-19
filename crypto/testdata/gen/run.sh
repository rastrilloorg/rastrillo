#!/bin/sh
# run.sh builds the golden-v2 generator against a pinned OpenSSL, fetches
# the pinned inputs it does not have yet, and runs it. gen.c says what
# the generator is. The Makefile's golden-v2 targets call this, and hub
# CI calls it on every push through golden-v2-check.
#
#   run.sh check         verify the inputs, recompute the published
#                        vectors, write nothing
#   run.sh write FILE    the same, then write FILE
#   run.sh verify FILE   the same, then compare what would be written
#                        with FILE, byte for byte
#   run.sh selftest      show every published value and every input
#                        stopping the run (selftest.sh)
#
# It needs what building OpenSSL needs, a C compiler, make, perl and tar,
# and curl to fetch OpenSSL and the inputs the first time.
#
#   GOLDEN_V2_CACHE  where the OpenSSL build and the inputs are kept
#                    between runs; by default .build/golden-v2 in the
#                    checkout. Runs at the same time may share one
#   GOLDEN_V2_JOBS   how many compilers build OpenSSL at once; 4, or
#                    one a core in a hub CI step, which has its machine
#                    to itself
#   CC               the compiler; cc
#   TMPDIR           where the scratch directory is made
set -eu

usage() {
    echo "usage: run.sh check | write FILE | verify FILE | selftest" >&2
    exit 2
}

case "${1:-}" in
check | selftest) [ $# -eq 1 ] || usage ;;
write | verify) [ $# -eq 2 ] || usage ;;
*) usage ;;
esac

# The OpenSSL that writes the file is pinned as the inputs are, by URL
# and SHA-256. The file records the version that wrote it, so another
# OpenSSL writes another file, and no machine's own can be counted on:
# Homebrew has moved past this release, and Ubuntu 24.04, which hub CI
# runs on, has 3.0 with no ML-KEM at all. This is the release's own
# tarball. Its SHA-256 is the one the release publishes beside it, and
# its signature is good under OpenSSL's release-signing certificate,
# B146 647E 45A7 B339 47AB 226B 2A2C 87D1 6169 2D40. Only the static
# libcrypto is built, half a minute on four cores, and it is kept.
openssl_version=4.0.3
openssl_sha256=325b5c806167c13b40b1ffeadfe0248197c00eccc4cf123ec1e28d2d2fd216d9
openssl_release=openssl-$openssl_version
openssl_url=https://github.com/openssl/openssl/releases/download
openssl_url=$openssl_url/$openssl_release/$openssl_release.tar.gz
openssl_options="no-shared no-tests no-apps no-docs"

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd)
cache=${GOLDEN_V2_CACHE:-$root/.build/golden-v2}
if [ -n "${GOLDEN_V2_JOBS-}" ]; then
    jobs=$GOLDEN_V2_JOBS
elif [ -n "${AMADAN_CI-}" ] && command -v nproc >/dev/null 2>&1; then
    jobs=$(nproc)
else
    jobs=4
fi
mkdir -p "$cache/inputs"
cache=$(cd "$cache" && pwd)
inputs=$cache/inputs

# The binary, the OpenSSL source while it builds and the self-test's
# copies all go in one scratch directory. It is removed however the
# script ends, with whatever this run still has of its own in the
# cache: the lock, a build being staged, a download in flight.
scratch=$(mktemp -d "${TMPDIR:-/tmp}/golden-v2.XXXXXX")
locked=
staging=
fetching=
cleanup() {
    [ -z "$locked" ] || rmdir "$cache/lock" 2>/dev/null || true
    [ -z "$staging" ] || rm -rf "$staging"
    [ -z "$fetching" ] || rm -f "$fetching"
    rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT TERM HUP

sha256_of() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | cut -d' ' -f1
    else
        shasum -a 256 "$1" | cut -d' ' -f1
    fi
}

# Several runs can share one cache: two checkouts pointed at it, or two
# jobs on a runner that keeps its GOCACHE. So nothing in the cache is
# ever written in place. A file or a build is made under a name of this
# run's own and put in place by a rename, which another run sees as
# nothing or as all of it, and a build that is in place is never
# replaced or removed, because its directory is named for its recipe.
#
# lock is on top of that and only saves work: one run at a time fills
# the cache, and the next waits and then finds it filled instead of
# building OpenSSL beside it. It is a directory because mkdir is atomic
# everywhere this runs. A holder that has not let go in five minutes is
# taken for dead: its lock is removed, so that later runs do not wait
# for it too, and this run goes on without one. If the holder was only
# slow, two runs fill the cache at once, which costs time and nothing
# else.
lock_wait=300
lock() {
    [ -z "$locked" ] || return 0
    waited=0
    until mkdir "$cache/lock" 2>/dev/null; do
        # Another run holds it, unless nothing can be made here at all.
        if [ ! -w "$cache" ]; then
            echo "run.sh: cannot write in $cache" >&2
            exit 1
        fi
        if [ "$waited" -ge "$lock_wait" ]; then
            echo "run.sh: $cache/lock was not let go in $lock_wait" \
                "seconds; going on without it" >&2
            rmdir "$cache/lock" 2>/dev/null || true
            return 0
        fi
        [ "$waited" -ne 0 ] ||
            echo "run.sh: waiting for another run to fill $cache"
        sleep 1
        waited=$((waited + 1))
    done
    locked=1
}

unlock() {
    [ -z "$locked" ] || rmdir "$cache/lock" 2>/dev/null || true
    locked=
}

# fetch URL SHA256 FILE downloads FILE, and keeps it only if its SHA-256
# is the pinned one. The generator is what refuses a changed input; the
# hash is looked at here as well so that a bad download is never kept
# for next time. The download is made beside FILE and renamed onto it.
fetch() {
    fetching=$(mktemp "$3.XXXXXX")
    if ! curl -fsSL --retry 3 --retry-all-errors --connect-timeout 20 \
        -o "$fetching" "$1"; then
        echo "run.sh: could not fetch $1. The check did not get as far" \
            "as the vectors: it needs the network for whatever is not" \
            "kept in $cache." >&2
        exit 1
    fi
    fetched=$(sha256_of "$fetching")
    if [ "$fetched" != "$2" ]; then
        echo "run.sh: $1 has SHA-256 $fetched, not the pinned $2:" \
            "not kept" >&2
        exit 1
    fi
    # mktemp's file is its owner's alone; a kept one is anybody's to
    # read, as far as the cache's own directory lets them.
    chmod 644 "$fetching"
    mv -f "$fetching" "$3"
    fetching=
}

# The recipe says what a build is made from and how it is kept (raise
# the layout number when that changes). The build's directory is named
# for it, so a kept build is never a stale one, and a run with another
# recipe makes another directory instead of replacing this one under a
# run that is using it.
recipe="$openssl_sha256 $openssl_options, layout 3"
printf '%s\n' "$recipe" >"$scratch/recipe"
recipe_id=$(sha256_of "$scratch/recipe" | cut -c1-12)
openssl=$cache/openssl-$openssl_version-$recipe_id

build_openssl() {
    echo "run.sh: building OpenSSL $openssl_version, once; it is kept in" \
        "$cache"
    fetch "$openssl_url" "$openssl_sha256" "$scratch/openssl.tar.gz"
    mkdir "$scratch/openssl"
    tar -xzf "$scratch/openssl.tar.gz" -C "$scratch/openssl" \
        --strip-components=1
    # The options are meant to split into words. MAKEFLAGS is emptied
    # because this usually runs under the checkout's own make, whose
    # flags are not for OpenSSL's.
    # shellcheck disable=SC2086
    if ! (cd "$scratch/openssl" &&
        ./Configure $openssl_options &&
        MAKEFLAGS='' make -j"$jobs" build_generated &&
        MAKEFLAGS='' make -j"$jobs" libcrypto.a) \
        >"$scratch/openssl.log" 2>&1; then
        tail -n 40 "$scratch/openssl.log" >&2
        echo "run.sh: OpenSSL $openssl_version did not build" >&2
        exit 1
    fi
    # Staged in the cache, so that the rename stays on one filesystem,
    # under a name no other run has.
    staging=$(mktemp -d "$cache/staging.XXXXXX")
    mkdir "$staging/include" "$staging/lib"
    cp -R "$scratch/openssl/include/openssl" "$staging/include/"
    cp "$scratch/openssl/libcrypto.a" "$staging/lib/"
    # What a program linking the static libcrypto must link as well on
    # this platform, -ldl -pthread on Linux, as OpenSSL's own Makefile
    # has it for its programs.
    sed -n 's/^CNF_EX_LIBS= *//p; s/^EX_LIBS= *//p' \
        "$scratch/openssl/Makefile" | tr '\n' ' ' >"$staging/ex_libs"
    cp "$scratch/recipe" "$staging/recipe"
    chmod 755 "$staging"
    # rename(2) puts the whole directory in place, or fails and leaves
    # the one another run put there meanwhile, which is the same build.
    # mv would not do: given a directory that exists, it moves the new
    # one inside it. perl is here already, for OpenSSL's Configure.
    if ! perl -e 'exit(rename($ARGV[0], $ARGV[1]) ? 0 : 1)' \
        "$staging" "$openssl" && [ ! -f "$openssl/recipe" ]; then
        echo "run.sh: cannot put the build in $openssl" >&2
        exit 1
    fi
    rm -rf "$staging" "$scratch/openssl" "$scratch/openssl.tar.gz" \
        "$scratch/openssl.log"
    staging=
}

if [ ! -f "$openssl/recipe" ]; then
    lock
    # Again under the lock: the run this one waited for has built it.
    [ -f "$openssl/recipe" ] || build_openssl
fi
echo "run.sh: OpenSSL $openssl_version from $openssl_url," \
    "SHA-256 $openssl_sha256"

# No -Werror: the compiler is whatever the machine has, and a new
# warning from a newer one must not turn every branch red. What holds
# the generator is the published values and the byte comparison.
# shellcheck disable=SC2046
${CC:-cc} -std=c11 -O2 -Wall -Wextra -DOPENSSL_NO_DEPRECATED \
    -I"$openssl/include" -o "$scratch/gen" "$here"/*.c \
    "$openssl/lib/libcrypto.a" $(cat "$openssl/ex_libs")

# kept NAME SHA256: the cache has this input and it is the pinned bytes.
# One whose hash is no longer the pinned one is fetched again: the pin
# changed, and the cache is only a cache. Inputs are kept by name, so
# two runs at once whose pins for one name differ fetch over each
# other, and the generator stops the one that then reads the other's
# bytes, at that input's hash. Run again, it passes.
kept() {
    [ -f "$inputs/$1" ] && [ "$(sha256_of "$inputs/$1")" = "$2" ]
}

# From a file, not a pipe: the lock taken in the loop has to be this
# shell's to let go.
"$scratch/gen" -pins >"$scratch/pins"
while read -r name pinned url; do
    kept "$name" "$pinned" && continue
    lock
    # Again under the lock: another run may just have fetched it.
    kept "$name" "$pinned" && continue
    echo "run.sh: fetching $name"
    fetch "$url" "$pinned" "$inputs/$name"
done <"$scratch/pins"
unlock

case "$1" in
check) "$scratch/gen" -inputs "$inputs" ;;
write) "$scratch/gen" -inputs "$inputs" -out "$2" ;;
verify)
    "$scratch/gen" -inputs "$inputs" -out "$scratch/golden-v2.json"
    if ! cmp -s "$scratch/golden-v2.json" "$2"; then
        echo "run.sh: $2 is NOT what the generator writes. The lines" \
            "that differ, the committed one first:" >&2
        diff "$2" "$scratch/golden-v2.json" | cut -c1-160 | head -n 20 >&2
        echo "run.sh: if crypto/testdata/gen changed on purpose, run" \
            "make golden-v2 and commit the file with it. Never edit the" \
            "file by hand." >&2
        exit 1
    fi
    echo "run.sh: $2 is byte for byte what the generator writes"
    ;;
selftest) "$here/selftest.sh" "$scratch/gen" "$inputs" "$scratch" ;;
esac
