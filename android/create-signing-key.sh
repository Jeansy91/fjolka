#!/usr/bin/env bash
# Creates the key that signs the Android app and stores it in the GitHub
# repository secrets ANDROID_KEYSTORE and ANDROID_KEYSTORE_PASSWORD, which CI
# uses (docs/android.md). Needs openssl and a signed-in gh; works in Git Bash.
#
#   android/create-signing-key.sh [--repo OWNER/NAME] [--force] [FILE]
#
# FILE is the key file to create, ~/fjolka-signing.p12 by default; the password
# goes into FILE.password. Existing files are never overwritten.
set -euo pipefail
umask 077

usage() {
  echo "usage: ${0##*/} [--repo OWNER/NAME] [--force] [FILE]"
  echo "  --force  replace the secrets if they exist. Installed apps only accept"
  echo "           updates signed with the old key!"
}
die() {
  echo "error: $*" >&2
  exit 1
}

force=false
repo=""
out=""
while [ $# -gt 0 ]; do
  case "$1" in
    --force) force=true ;;
    --repo)
      [ $# -ge 2 ] || die "--repo needs OWNER/NAME"
      repo="$2"
      shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    -*) die "unknown option $1" ;;
    *)
      [ -z "$out" ] || die "only one file"
      out="$1"
      ;;
  esac
  shift
done
out="${out:-$HOME/fjolka-signing.p12}"

command -v openssl >/dev/null || die "openssl is not installed"
command -v gh >/dev/null || die "gh (GitHub CLI) is not installed"

# The files must not end up in a repository, where they could be committed.
name="$(basename -- "$out")"
dir="$(cd -- "$(dirname -- "$out")" 2>/dev/null && pwd -P)" || die "the folder of $out does not exist"
out="${dir%/}/$name"
pwfile="$out.password"
d="$dir"
while :; do
  [ ! -e "${d%/}/.git" ] || die "$out is inside a Git repository ($d); choose a place outside"
  parent="$(dirname -- "$d")"
  [ "$parent" != "$d" ] || break
  d="$parent"
done
for f in "$out" "$pwfile"; do
  if [ -e "$f" ] || [ -L "$f" ]; then
    die "$f exists already; it is not overwritten"
  fi
done

if [ -z "$repo" ]; then
  script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
  repo="$(cd -- "$script_dir" && gh repo view --json nameWithOwner --jq .nameWithOwner)" ||
    die "cannot tell the repository; pass --repo OWNER/NAME (and check 'gh auth status')"
  repo="${repo%$'\r'}"
fi

# A new key cuts off every installed app, so existing secrets stay.
secrets="$(gh secret list --repo "$repo")" || die "cannot list the secrets of $repo (check 'gh auth status')"
if grep -Eq '^ANDROID_KEYSTORE(_PASSWORD)?([[:space:]]|$)' <<<"$secrets"; then
  "$force" || die "$repo has a signing key already. A new one means everybody has to remove and reinstall the app. If you really want that: --force"
  echo "Replacing the signing key of $repo (--force)." >&2
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT TERM

echo "Creating an RSA 4096 key, which takes a moment ..."
# Relative file names inside $tmp, so that Git Bash can be told not to turn
# "/CN=Fjolka" into a Windows path without breaking the other arguments.
(
  cd "$tmp"
  export MSYS_NO_PATHCONV=1 MSYS2_ARG_CONV_EXCL='*'
  openssl rand -hex 24 | tr -d '\r\n' >password
  # The private key is encrypted from the start.
  openssl req -x509 -newkey rsa:4096 -sha256 -days 10950 -subj "/CN=Fjolka" \
    -keyout key.pem -out cert.pem -passout file:password 2>openssl.log ||
    {
      cat openssl.log >&2
      exit 1
    }
  # AES and SHA-256, which JDK 21 and apksigner read, whatever the defaults of
  # this openssl are.
  FJOLKA_P12_PASSWORD="$(cat password)" openssl pkcs12 -export -name fjolka \
    -inkey key.pem -in cert.pem -out key.p12 \
    -keypbe AES-256-CBC -certpbe AES-256-CBC -macalg sha256 \
    -passin env:FJOLKA_P12_PASSWORD -passout env:FJOLKA_P12_PASSWORD
) || die "openssl failed"

# noclobber: never overwrite, even a file that appeared meanwhile.
(set -o noclobber && cat "$tmp/key.p12" >"$out") || die "cannot write $out"
(set -o noclobber && cat "$tmp/password" >"$pwfile") || die "cannot write $pwfile"
chmod 600 "$out" "$pwfile"

manual() {
  echo "The key is in $out, but the secrets of $repo are not both set. Set them with:" >&2
  echo "  openssl base64 -A -in '$out' | gh secret set ANDROID_KEYSTORE --repo $repo" >&2
  echo "  gh secret set ANDROID_KEYSTORE_PASSWORD --repo $repo < '$pwfile'" >&2
  exit 1
}
# Over stdin, so that neither shows up in the process list.
openssl base64 -A -in "$out" | gh secret set ANDROID_KEYSTORE --repo "$repo" || manual
gh secret set ANDROID_KEYSTORE_PASSWORD --repo "$repo" <"$pwfile" || manual

cat <<END
Done: $repo has its signing key.

Keep a copy of BOTH files somewhere safe, such as a password manager:
  $out
  $pwfile
GitHub never shows secrets again. Without the files and the secrets nobody can
publish an update for installed apps.
END
