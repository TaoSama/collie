# Sourced by macOS CI jobs. Only the public leaf is trusted, for code signing.
release_ci_leaf="$RUNNER_TEMP/duomu-signing-leaf.pem"
release_ci_keychain=/Library/Keychains/System.keychain

trust_release_leaf() {
  local openssl
  openssl="$(brew --prefix openssl@3)/bin/openssl"
  "$openssl" pkcs12 -legacy -in "$1" -passin "file:$2" -clcerts -nokeys |
    "$openssl" x509 -out "$release_ci_leaf"
  sudo -n security add-trusted-cert -d -r trustRoot -p codeSign -k "$release_ci_keychain" "$release_ci_leaf"
}

# Hosted runners use a fresh VM per job. System trust is discarded with the VM.
remove_release_leaf() { rm -f "$release_ci_leaf"; }
