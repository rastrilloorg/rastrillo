#!/bin/sh
# Runs a command beside a real MySQL or Postgres server.
#
#   hack/databases.sh mysql-8.0|mysql-8.4|postgres-15|postgres-18 cmd...
#
# The server is fetched once, refused unless its SHA-256 is the pinned
# one, and kept in DATABASES_CACHE. It runs on an empty data directory,
# listens on 127.0.0.1 on a free port, and is stopped and deleted when
# the command ends. The command finds it in RASTRILLO_TEST_MYSQL or
# RASTRILLO_TEST_POSTGRES, and its name in RASTRILLO_TEST_SERVER.
# Containers would be simpler, but a runner's sandbox has none.
#
# Nothing here is safe for data anyone wants: the servers skip syncing to
# disk, because a test database that dies is made again.
set -eu

cache=${DATABASES_CACHE:?set DATABASES_CACHE, or use make databases}
which=${1:?usage: databases.sh <server> cmd...}
shift

case "$(uname -sm)" in
"Linux x86_64") chip=x86_64 jar=amd64 ;;
"Linux aarch64") chip=aarch64 jar=arm64v8 ;;
*)
	echo "databases: there are pinned servers for Linux only; start your" >&2
	echo "own and set RASTRILLO_TEST_MYSQL or RASTRILLO_TEST_POSTGRES" >&2
	exit 1
	;;
esac

mysql=https://repo.mysql.com/yum
rpm=docker/el/9/$chip/mysql-community-server-minimal
maven=https://repo1.maven.org/maven2/io/zonky/test/postgres
maven=$maven/embedded-postgres-binaries-linux-$jar
jar=embedded-postgres-binaries-linux-$jar
# mysqld links libaio, which slim images lack and Ubuntu has under another
# name; it is built from Debian's copy of the source.
aio=https://snapshot.debian.org/archive/debian/20250801T000000Z
aio=$aio/pool/main/liba/libaio/libaio_0.3.113.orig.tar.gz
aio_sum=2c44d1c5fd0d43752287c9ae1eb9c023f04ef848ea8d4aafa46e9aedb678200b

case "$which" in
mysql-8.0) url=$mysql/mysql-8.0-community/$rpm-8.0.45-1.el9.$chip.rpm ;;
mysql-8.4) url=$mysql/mysql-8.4-community/$rpm-8.4.6-1.el9.$chip.rpm ;;
postgres-15) url=$maven/15.20.0/$jar-15.20.0.jar ;;
postgres-18) url=$maven/18.7.0/$jar-18.7.0.jar ;;
*)
	echo "databases: no server called $which" >&2
	exit 2
	;;
esac
case "$which $chip" in
"mysql-8.0 x86_64")
	sum=e3308554e25d8e4756907500dcd34b110ac87dd768e5acd4037dc586b471e39c
	;;
"mysql-8.0 aarch64")
	sum=b7bd8e4cd33ae58993f6552abdd4e70f713fc37cdbcce7684acd03a6e9f282b9
	;;
"mysql-8.4 x86_64")
	sum=7a8f742a4858526bbf600cd52e2fde064ea3fe26f9e1ebb7f4110ef29f6a223e
	;;
"mysql-8.4 aarch64")
	sum=d7b644706f9edee90a73c24f88d0ff764ded669fa40fe1606c2c0a915ae83966
	;;
"postgres-15 x86_64")
	sum=d3cffb109f1efe8a5c8c3047188c08320960c099dc1499357bf721b63eed78b5
	;;
"postgres-15 aarch64")
	sum=c522fabf44e747d73e539d8213e4c3e3f7baae6b6956e5f018c06a2b658e5625
	;;
"postgres-18 x86_64")
	sum=10a1954a80519c634b59a9c452c3a4c5ea24c409fa0a65ba28b76f36157edecc
	;;
"postgres-18 aarch64")
	sum=762b7e43792918748e1e19c027f3ea2b294e8574c58a110faeef0e239affac0f
	;;
esac

mkdir -p "$cache"
cache=$(cd "$cache" && pwd)
work=$(mktemp -d)
made=
server=
# One the caller has set would be used beside this one, or instead of it.
unset RASTRILLO_TEST_MYSQL RASTRILLO_TEST_POSTGRES
stop() {
	status=$?
	trap - EXIT INT TERM
	if [ -n "$server" ]; then
		kill -INT "$server" 2>/dev/null || true
		if [ "${which%%-*}" = mysql ]; then
			kill -TERM "$server" 2>/dev/null || true
		fi
		wait "$server" 2>/dev/null || true
	fi
	rm -rf "$work"
	[ -z "$made" ] || rm -rf "$made"
	exit "$status"
}
trap stop EXIT
trap 'exit 130' INT TERM

# fetch <url> <sha256> <file>
fetch() {
	curl -fsSL --retry 3 -o "$3" "$1"
	echo "$2  $3" | sha256sum -c - >/dev/null || {
		echo "databases: $1 is not the pinned file" >&2
		exit 1
	}
}

fail() {
	echo "databases: $which did not start:" >&2
	tail -n 40 "$work/log" >&2
	exit 1
}

# What a server needs to forget about disks. Preparing MySQL's data
# directory takes twenty seconds with syncing and two without.
quick_mysql="--skip-log-bin --innodb-flush-log-at-trx-commit=0
	--innodb-flush-method=nosync --innodb-doublewrite=OFF"
user=
[ "$(id -u)" -eq 0 ] && user=--user=root

# mysqld <home> args...
mysqld() {
	from=$1
	shift
	# shellcheck disable=SC2086 # several options, on purpose
	LD_LIBRARY_PATH=$from/lib exec "$from/usr/sbin/mysqld" --no-defaults \
		--basedir="$from/usr" --secure-file-priv=NULL $user $quick_mysql "$@"
}

# Unpacked beside the cache and renamed into place, so a run cut short,
# or two runs at once, never leave a half-unpacked server behind. The
# checksum is in the name: a new pin is a new directory. An empty data
# directory is prepared here once, and each run copies it.
home=$cache/$which-$(printf %.12s "$sum")

# files <home> is a checksum of the names in it and of where links lead. A
# CI cache may drop links or empty directories, and has to be noticed.
files() {
	(cd "$1" && find . ! -path ./.files -printf '%y %p %l\n') |
		LC_ALL=C sort | sha256sum
}

# One run at a time, or one could throw away what another has just made.
exec 9>"$cache/.$which.lock"
flock 9
if [ -d "$home" ] && [ "$(files "$home")" != "$(cat "$home/.files" \
	2>/dev/null)" ]; then
	echo "databases: the kept $which is not complete"
	rm -rf "$home"
fi
if [ ! -d "$home" ]; then
	echo "databases: fetching $which"
	made=$(mktemp -d "$cache/.new-XXXXXX")
	fetch "$url" "$sum" "$work/server"
	case "$which" in
	mysql-*)
		# An RPM is some headers and then a compressed cpio archive.
		python3 -c 'import sys
file = open(sys.argv[1], "rb").read()
sys.stdout.buffer.write(file[file.index(b"\x28\xb5\x2f\xfd"):])' \
			"$work/server" | zstd -dq |
			(cd "$made" && cpio -idm --quiet --no-absolute-filenames)
		mkdir "$made/lib"
		fetch "$aio" "$aio_sum" "$work/aio"
		mkdir "$work/aio-src"
		tar -xzf "$work/aio" -C "$work/aio-src" --strip-components=1
		make -s -C "$work/aio-src/src" CFLAGS="-O2 -fPIC -I." all \
			>"$work/log" 2>&1 || fail
		cp "$work"/aio-src/src/libaio.so.1.* "$made/lib/libaio.so.1"
		(mysqld "$made" --initialize-insecure --datadir="$made/data") \
			>"$work/log" 2>&1 || fail
		;;
	postgres-*)
		python3 -c 'import sys, zipfile
jar = zipfile.ZipFile(sys.argv[1])
name = next(name for name in jar.namelist() if name.endswith(".txz"))
sys.stdout.buffer.write(jar.read(name))' "$work/server" | tar -xJ -C "$made"
		"$made/bin/initdb" -D "$made/data" -U postgres -A trust -N \
			-E UTF8 --locale=C >"$work/log" 2>&1 || fail
		;;
	esac
	files "$made" >"$work/files"
	mv "$work/files" "$made/.files"
	mv -T "$made" "$home"
	made=
	rm -rf "$work"/*
fi
exec 9>&-

# A port the system says is free. Another process could take it before
# the server does; the server then fails to start, and says so.
port=$(python3 -c 'import socket
s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')

cp -a --reflink=auto "$home/data" "$work/data"

case "$which" in
mysql-*)
	# One of the two ends a whole transaction when it has waited too long
	# for a lock. The other, as MySQL does by itself, ends the statement.
	timeouts=OFF
	[ "$which" = mysql-8.0 ] && timeouts=ON
	mysqld "$home" --datadir="$work/data" --bind-address=127.0.0.1 \
		--innodb-rollback-on-timeout="$timeouts" \
		--port="$port" --mysqlx=OFF --socket="$work/s" \
		--pid-file="$work/pid" --max-connections=500 >"$work/log" 2>&1 &
	server=$!
	ready() {
		LD_LIBRARY_PATH=$home/lib "$home/usr/bin/mysqladmin" --no-defaults \
			-uroot -S "$work/s" ping
	}
	RASTRILLO_TEST_MYSQL="root@tcp(127.0.0.1:$port)/"
	export RASTRILLO_TEST_MYSQL
	;;
postgres-*)
	"$home/bin/postgres" -D "$work/data" -h 127.0.0.1 -p "$port" \
		-k "$work" -c fsync=off -c synchronous_commit=off \
		-c full_page_writes=off -c max_connections=500 \
		>"$work/log" 2>&1 &
	server=$!
	ready() { grep -q "ready to accept connections" "$work/log"; }
	RASTRILLO_TEST_POSTGRES="postgres://postgres@127.0.0.1:$port/postgres"
	RASTRILLO_TEST_POSTGRES="$RASTRILLO_TEST_POSTGRES?sslmode=disable"
	export RASTRILLO_TEST_POSTGRES
	;;
esac

RASTRILLO_TEST_SERVER=$which
export RASTRILLO_TEST_SERVER
tries=0
until ready >/dev/null 2>&1; do
	kill -0 "$server" 2>/dev/null || fail
	tries=$((tries + 1))
	[ "$tries" -lt 300 ] || fail
	sleep 0.2
done
echo "databases: $which on 127.0.0.1:$port"
"$@"
