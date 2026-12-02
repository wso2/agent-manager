#!/bin/sh
# Keeps the OTel collector's public keys file current; written by
# `amp-observability init`, needs sh and curl. Fetches Agent Manager's key set
# at start and then every {{ .Seconds }} seconds, and replaces the file, by
# rename, only with a complete transfer of a key set that holds a key;
# otherwise it keeps the last good file and logs one line. It never prints
# what it fetched.
url={{ shq .URL }}
keys={{ shq .File }}
while :; do
	code=$(curl -sS --max-time 5 -o "$keys.tmp" -w '%{http_code}' "$url" 2>/dev/null)
	rc=$?
	if [ "$rc" = 0 ] && [ "$code" = 200 ] && [ -s "$keys.tmp" ] && grep -q '"keys"' "$keys.tmp" && grep -q '"kty"' "$keys.tmp"; then
		mv -f "$keys.tmp" "$keys"
	else
		rm -f "$keys.tmp"
		echo "refresh-keys: kept the last keys file; the key set fetch returned HTTP ${code:-000} (curl exit $rc)" >&2
	fi
	sleep {{ .Seconds }}
done
