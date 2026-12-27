#!/bin/sh
# apk-mirror: v1: runs apk through a package cache when the build has one. The
# build passes the cache URL as the BuildKit secret apk_mirror (for example
# `--secret id=apk_mirror,env=DEVCACHE_APK_MIRROR`), which a RUN mounts as
# APK_MIRROR. Without a cache the secret is empty and apk uses the repositories
# file as it is. A Dockerfile RUN bind-mounts this script (never COPYs it) and
# the repositories file is restored however apk exits, so no layer keeps the
# mirror; a secret, unlike a build argument, is in no history entry either. apk
# still checks the signed APKINDEX and every package's hash.
#
#   usage (in a Dockerfile RUN): apk-mirror <apk arguments...>
#
# APK_REPOSITORIES overrides /etc/apk/repositories for tests alone.
set -eu

repos=${APK_REPOSITORIES:-/etc/apk/repositories}
mirror=${APK_MIRROR:-}
if [ -z "$mirror" ]; then
	exec apk "$@"
fi
case $mirror in
http://* | https://*) ;;
*)
	echo "apk-mirror: APK_MIRROR '$mirror' is not an http(s) URL" >&2
	exit 2
	;;
esac
mirror=${mirror%/}
saved=$(mktemp)
cp "$repos" "$saved"
restore() { cat "$saved" >"$repos" && rm -f "$saved"; }
trap restore EXIT
sed -i "s#https\{0,1\}://dl-cdn\.alpinelinux\.org/alpine#$mirror#" "$repos"
apk "$@"
