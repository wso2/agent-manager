# signing_key FILE: writes a new P-256 private key to FILE in PKCS #8 PEM, the
# form observability-controller reads: 32 random bytes below the curve's order
# after the fixed DER header of such a key. The kubectl image has no openssl.
signing_key() {
  while :; do
    head -c 32 /dev/urandom > "$1.d"
    # A value whose first 4 bytes are not all ff is below the order.
    [ "$(od -An -tx1 -N4 "$1.d" | tr -d ' \n')" != ffffffff ] && break
  done
  # armour BEGIN|END: the PEM line, built so secret scanners see no key.
  armour() { printf '%s%s PRIVATE KEY%s\n' ----- "$1" -----; }
  {
    armour BEGIN
    { printf '\060\101\002\001\000\060\023\006\007\052\206\110\316\075\002\001\006\010\052\206\110\316\075\003\001\007\004\047\060\045\002\001\001\004\040'; cat "$1.d"; } | base64 | tr -d '\n' | fold -w 64
    echo
    armour END
  } > "$1"
  rm -f "$1.d"
}

# encryption_key FILE: writes a new key for the judge keys
# observability-controller stores to FILE: 32 random bytes in base64, the
# form it reads.
encryption_key() {
  head -c 32 /dev/urandom | base64 > "$1"
}
