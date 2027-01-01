#!/usr/bin/env bash
# Offline test suite for scripts/install.sh (no network, no Go build).
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
install_script="${script_dir}/../install.sh"

work_dir="$(mktemp -d)"
trap 'rm -rf "${work_dir}"' EXIT

fail() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

sha256_of() {
  local path="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${path}" | awk '{ print tolower($1) }'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "${path}" | awk '{ print tolower($1) }'
  else
    fail "need sha256sum or shasum to build test fixtures"
  fi
}

assert_no_installed_binary() {
  local dir="$1"
  if [[ -e "${dir}/eshu-local" ]]; then
    fail "unexpected installed binary at ${dir}/eshu-local"
  fi
  if compgen -G "${dir}/.eshu-local.tmp.*" >/dev/null; then
    fail "leftover staged temp binary in ${dir}"
  fi
}

valid_dir="${work_dir}/release-valid"
mkdir -p "${valid_dir}"
assets=(
  eshu-local-linux-x86_64
  eshu-local-linux-arm64
  eshu-local-macos-arm64
  eshu-local-macos-x86_64
)
: >"${valid_dir}/SHA256SUMS"
for asset in "${assets[@]}"; do
  cat >"${valid_dir}/${asset}" <<EOF
#!/bin/sh
printf 'eshu-local-fixture:%s\n' '${asset}'
EOF
  sum="$(sha256_of "${valid_dir}/${asset}")"
  printf '%s  %s\n' "${sum}" "${asset}" >>"${valid_dir}/SHA256SUMS"
done

check_valid_target() {
  local os="$1"
  local arch="$2"
  local expected_asset="$3"
  local dest="${work_dir}/install-${expected_asset}"
  local out_file="${work_dir}/out-${expected_asset}.txt"

  if ! ESHU_LOCAL_OS="${os}" \
    ESHU_LOCAL_ARCH="${arch}" \
    ESHU_LOCAL_INSTALL_DIR="${dest}" \
    ESHU_LOCAL_RELEASE_BASE_URL="file://${valid_dir}" \
    sh "${install_script}" >"${out_file}" 2>&1; then
    cat "${out_file}" >&2
    fail "valid install failed for ${os}/${arch}"
  fi

  [[ -x "${dest}/eshu-local" ]] || fail "installed binary is not executable for ${expected_asset}"
  got="$("${dest}/eshu-local")"
  [[ "${got}" == "eshu-local-fixture:${expected_asset}" ]] || fail "unexpected binary output '${got}' for ${expected_asset}"
  if ! awk '/eshu-local index/ { found=1 } END { exit !found }' "${out_file}"; then
    fail "missing next-step guidance in output for ${expected_asset}"
  fi
  if ! awk '/eshu-deploy/ { found=1 } END { exit !found }' "${out_file}"; then
    fail "missing org-scale guidance in output for ${expected_asset}"
  fi
}

check_valid_target Linux x86_64 eshu-local-linux-x86_64
check_valid_target Linux aarch64 eshu-local-linux-arm64
check_valid_target Darwin arm64 eshu-local-macos-arm64
check_valid_target Darwin x86_64 eshu-local-macos-x86_64

tampered_dir="${work_dir}/release-tampered"
cp -R "${valid_dir}" "${tampered_dir}"
printf '#!/bin/sh\necho tampered\n' >"${tampered_dir}/eshu-local-linux-x86_64"
tampered_dest="${work_dir}/install-tampered"
tampered_err="${work_dir}/err-tampered.txt"
if ESHU_LOCAL_OS=Linux \
  ESHU_LOCAL_ARCH=x86_64 \
  ESHU_LOCAL_INSTALL_DIR="${tampered_dest}" \
  ESHU_LOCAL_RELEASE_BASE_URL="file://${tampered_dir}" \
  sh "${install_script}" >"${tampered_err}" 2>&1; then
  fail "expected checksum mismatch to fail"
fi
if ! awk '/SHA256 mismatch/ { found=1 } END { exit !found }' "${tampered_err}"; then
  cat "${tampered_err}" >&2
  fail "expected SHA256 mismatch message"
fi
assert_no_installed_binary "${tampered_dest}"

missing_sum_dir="${work_dir}/release-missing-sum"
cp -R "${valid_dir}" "${missing_sum_dir}"
awk '$2 != "eshu-local-macos-arm64"' "${valid_dir}/SHA256SUMS" >"${missing_sum_dir}/SHA256SUMS"
missing_dest="${work_dir}/install-missing-sum"
missing_err="${work_dir}/err-missing-sum.txt"
if ESHU_LOCAL_OS=Darwin \
  ESHU_LOCAL_ARCH=arm64 \
  ESHU_LOCAL_INSTALL_DIR="${missing_dest}" \
  ESHU_LOCAL_RELEASE_BASE_URL="file://${missing_sum_dir}" \
  sh "${install_script}" >"${missing_err}" 2>&1; then
  fail "expected missing SHA256SUMS entry to fail"
fi
if ! awk '/missing or invalid in SHA256SUMS/ { found=1 } END { exit !found }' "${missing_err}"; then
  cat "${missing_err}" >&2
  fail "expected missing SHA256SUMS message"
fi
assert_no_installed_binary "${missing_dest}"

bad_os_dest="${work_dir}/install-bad-os"
bad_os_err="${work_dir}/err-bad-os.txt"
if ESHU_LOCAL_OS=freebsd \
  ESHU_LOCAL_ARCH=x86_64 \
  ESHU_LOCAL_INSTALL_DIR="${bad_os_dest}" \
  ESHU_LOCAL_RELEASE_BASE_URL="file://${valid_dir}" \
  sh "${install_script}" >"${bad_os_err}" 2>&1; then
  fail "expected unsupported OS to fail"
fi
if ! awk '/unsupported OS/ { found=1 } END { exit !found }' "${bad_os_err}"; then
  cat "${bad_os_err}" >&2
  fail "expected unsupported OS message"
fi
assert_no_installed_binary "${bad_os_dest}"

bad_arch_dest="${work_dir}/install-bad-arch"
bad_arch_err="${work_dir}/err-bad-arch.txt"
if ESHU_LOCAL_OS=Linux \
  ESHU_LOCAL_ARCH=riscv64 \
  ESHU_LOCAL_INSTALL_DIR="${bad_arch_dest}" \
  ESHU_LOCAL_RELEASE_BASE_URL="file://${valid_dir}" \
  sh "${install_script}" >"${bad_arch_err}" 2>&1; then
  fail "expected unsupported architecture to fail"
fi
if ! awk '/unsupported architecture/ { found=1 } END { exit !found }' "${bad_arch_err}"; then
  cat "${bad_arch_err}" >&2
  fail "expected unsupported architecture message"
fi
assert_no_installed_binary "${bad_arch_dest}"

default_home="${work_dir}/home-default"
default_tmp="${work_dir}/tmp-default"
mkdir -p "${default_home}" "${default_tmp}"
default_out="${work_dir}/out-default-home.txt"
if ! env -u ESHU_LOCAL_INSTALL_DIR \
  HOME="${default_home}" \
  TMPDIR="${default_tmp}" \
  ESHU_LOCAL_OS=Linux \
  ESHU_LOCAL_ARCH=x86_64 \
  ESHU_LOCAL_RELEASE_BASE_URL="file://${valid_dir}" \
  sh "${install_script}" >"${default_out}" 2>&1; then
  cat "${default_out}" >&2
  fail "default HOME/.local/bin install failed"
fi
[[ -x "${default_home}/.local/bin/eshu-local" ]] || fail "expected binary at ${default_home}/.local/bin/eshu-local"
[[ "$("${default_home}/.local/bin/eshu-local")" == "eshu-local-fixture:eshu-local-linux-x86_64" ]] || fail "unexpected default-home binary output"
if [[ -n "$(ls -A "${default_tmp}")" ]]; then
  fail "leftover temp files in ${default_tmp} after successful install"
fi

malformed_dir="${work_dir}/release-malformed"
cp -R "${valid_dir}" "${malformed_dir}"
printf 'deadbeef  eshu-local-linux-x86_64\n' >"${malformed_dir}/SHA256SUMS"
malformed_dest="${work_dir}/install-malformed"
malformed_tmp="${work_dir}/tmp-malformed"
malformed_err="${work_dir}/err-malformed.txt"
mkdir -p "${malformed_tmp}"
if TMPDIR="${malformed_tmp}" \
  ESHU_LOCAL_OS=Linux \
  ESHU_LOCAL_ARCH=x86_64 \
  ESHU_LOCAL_INSTALL_DIR="${malformed_dest}" \
  ESHU_LOCAL_RELEASE_BASE_URL="file://${malformed_dir}" \
  sh "${install_script}" >"${malformed_err}" 2>&1; then
  fail "expected malformed short-hex SHA256SUMS entry to fail"
fi
if ! awk '/missing or invalid in SHA256SUMS/ { found=1 } END { exit !found }' "${malformed_err}"; then
  cat "${malformed_err}" >&2
  fail "expected malformed SHA256SUMS entry to report missing or invalid in SHA256SUMS"
fi
assert_no_installed_binary "${malformed_dest}"
if [[ -n "$(ls -A "${malformed_tmp}")" ]]; then
  fail "leftover temp files in ${malformed_tmp} after failed install"
fi

dup_dir="${work_dir}/release-dup"
cp -R "${valid_dir}" "${dup_dir}"
cat "${valid_dir}/SHA256SUMS" >>"${dup_dir}/SHA256SUMS"
dup_dest="${work_dir}/install-dup"
dup_err="${work_dir}/err-dup.txt"
if ESHU_LOCAL_OS=Linux \
  ESHU_LOCAL_ARCH=x86_64 \
  ESHU_LOCAL_INSTALL_DIR="${dup_dest}" \
  ESHU_LOCAL_RELEASE_BASE_URL="file://${dup_dir}" \
  sh "${install_script}" >"${dup_err}" 2>&1; then
  fail "expected duplicate SHA256SUMS entry to fail"
fi
if ! awk '/missing or invalid in SHA256SUMS/ { found=1 } END { exit !found }' "${dup_err}"; then
  cat "${dup_err}" >&2
  fail "expected duplicate SHA256SUMS entry to report missing or invalid in SHA256SUMS"
fi
assert_no_installed_binary "${dup_dest}"

for bad_ver in ".." "." "v1.0.0?foo=bar" "v1.0.0/evil" "v1.0.0#frag"; do
  bad_ver_dest="${work_dir}/install-bad-ver"
  bad_ver_err="${work_dir}/err-bad-ver.txt"
  if env -u ESHU_LOCAL_RELEASE_BASE_URL \
    ESHU_LOCAL_OS=Linux \
    ESHU_LOCAL_ARCH=x86_64 \
    ESHU_LOCAL_VERSION="${bad_ver}" \
    ESHU_LOCAL_INSTALL_DIR="${bad_ver_dest}" \
    sh "${install_script}" >"${bad_ver_err}" 2>&1; then
    fail "expected invalid ESHU_LOCAL_VERSION '${bad_ver}' to fail"
  fi
  if ! awk '/invalid ESHU_LOCAL_VERSION/ { found=1 } END { exit !found }' "${bad_ver_err}"; then
    cat "${bad_ver_err}" >&2
    fail "expected invalid ESHU_LOCAL_VERSION message for '${bad_ver}'"
  fi
  assert_no_installed_binary "${bad_ver_dest}"
done

txt_dir="${work_dir}/release-sums-txt"
mkdir -p "${txt_dir}"
cp "${valid_dir}/eshu-local-linux-x86_64" "${txt_dir}/eshu-local-linux-x86_64"
cp "${valid_dir}/SHA256SUMS" "${txt_dir}/SHA256SUMS.txt"
txt_dest="${work_dir}/install-sums-txt"
txt_out="${work_dir}/out-sums-txt.txt"
if ! ESHU_LOCAL_OS=Linux \
  ESHU_LOCAL_ARCH=x86_64 \
  ESHU_LOCAL_INSTALL_DIR="${txt_dest}" \
  ESHU_LOCAL_RELEASE_BASE_URL="file://${txt_dir}" \
  sh "${install_script}" >"${txt_out}" 2>&1; then
  cat "${txt_out}" >&2
  fail "SHA256SUMS.txt fallback install failed"
fi
[[ -x "${txt_dest}/eshu-local" ]] || fail "expected binary installed via SHA256SUMS.txt fallback"
[[ "$("${txt_dest}/eshu-local")" == "eshu-local-fixture:eshu-local-linux-x86_64" ]] || fail "unexpected binary output via SHA256SUMS.txt fallback"

if ! awk '/^REPO_SLUG="eshu-hq\/eshu-local"$/ { found=1 } END { exit !found }' "${install_script}"; then
  fail "scripts/install.sh REPO_SLUG must target eshu-hq/eshu-local"
fi

# Exercise the real GitHub release URL builder for both pinned and latest
# installs using a stub curl first on PATH (no network required).
stub_bin="${work_dir}/stub-bin"
mkdir -p "${stub_bin}"
cat >"${stub_bin}/curl" <<'STUBEOF'
#!/usr/bin/env bash
set -euo pipefail
out=""
url=""
has_fail_flag=0
has_proto_https=0
has_tlsv12=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    -o)
      out="$2"
      shift 2
      ;;
    --proto)
      if [[ "${2:-}" == "=https" ]]; then
        has_proto_https=1
      fi
      shift 2
      ;;
    --tlsv1.2)
      has_tlsv12=1
      shift
      ;;
    -*)
      if [[ "$1" == *"f"* ]]; then
        has_fail_flag=1
      fi
      shift
      ;;
    *)
      url="$1"
      shift
      ;;
  esac
done
if [[ "${has_fail_flag}" -ne 1 || "${has_proto_https}" -ne 1 || "${has_tlsv12}" -ne 1 ]]; then
  printf 'stub curl missing required TLS/fail flags (f=%d proto=%d tls12=%d)\n' \
    "${has_fail_flag}" "${has_proto_https}" "${has_tlsv12}" >&2
  exit 2
fi
printf '%s\n' "${url}" >>"${STUB_CURL_LOG}"
asset="${url##*/}"
if [[ ! -f "${STUB_FIXTURE_DIR}/${asset}" ]]; then
  exit 22
fi
cp "${STUB_FIXTURE_DIR}/${asset}" "${out}"
STUBEOF
chmod +x "${stub_bin}/curl"

check_release_urls() {
  local version="$1"
  local want_prefix="$2"
  local tag_label="${version:-latest}"
  local url_log="${work_dir}/urls-${tag_label}.log"
  local dest="${work_dir}/install-url-${tag_label}"
  local out_file="${work_dir}/out-url-${tag_label}.txt"
  : >"${url_log}"

  if ! env -u ESHU_LOCAL_RELEASE_BASE_URL \
    PATH="${stub_bin}:${PATH}" \
    STUB_CURL_LOG="${url_log}" \
    STUB_FIXTURE_DIR="${valid_dir}" \
    ESHU_LOCAL_OS=Linux \
    ESHU_LOCAL_ARCH=x86_64 \
    ESHU_LOCAL_VERSION="${version}" \
    ESHU_LOCAL_INSTALL_DIR="${dest}" \
    sh "${install_script}" >"${out_file}" 2>&1; then
    cat "${out_file}" >&2
    fail "stub-curl install failed for version=${tag_label}"
  fi

  local want_bin="${want_prefix}/eshu-local-linux-x86_64"
  local want_sums="${want_prefix}/SHA256SUMS"
  if ! awk -v u="${want_bin}" '$0 == u { found=1 } END { exit !found }' "${url_log}"; then
    cat "${url_log}" >&2
    fail "expected release binary URL ${want_bin}"
  fi
  if ! awk -v u="${want_sums}" '$0 == u { found=1 } END { exit !found }' "${url_log}"; then
    cat "${url_log}" >&2
    fail "expected release checksum URL ${want_sums}"
  fi
  [[ -x "${dest}/eshu-local" ]] || fail "expected executable binary for url test ${tag_label}"
}

check_release_urls "v0.1.0" "https://github.com/eshu-hq/eshu-local/releases/download/v0.1.0"
check_release_urls "" "https://github.com/eshu-hq/eshu-local/releases/latest/download"

printf 'PASS: scripts/tests/test-install-sh.sh\n'
