# Sourced by macOS CI jobs. Only the public leaf is trusted, for code signing.
release_ci_leaf="$RUNNER_TEMP/duomu-signing-leaf.pem"
release_ci_keychain=/Library/Keychains/System.keychain

trust_release_leaf() {
  local openssl
  openssl="$(brew --prefix openssl@3)/bin/openssl"
  "$openssl" pkcs12 -legacy -in "$1" -passin "file:$2" -clcerts -nokeys |
    "$openssl" x509 -out "$release_ci_leaf"
  sudo security add-trusted-cert -d -r trustRoot -p codeSign -k "$release_ci_keychain" "$release_ci_leaf"
  touch "$release_ci_leaf.trusted"
}

remove_release_leaf() {
  local fingerprint
  if [[ -f "$release_ci_leaf.trusted" ]]; then
    fingerprint=$(openssl x509 -in "$release_ci_leaf" -noout -fingerprint -sha1 | cut -d= -f2 | tr -d :)
    sudo security remove-trusted-cert -d "$release_ci_leaf"
    sudo security delete-certificate -Z "$fingerprint" "$release_ci_keychain"
  fi
  rm -f "$release_ci_leaf" "$release_ci_leaf.trusted"
}
