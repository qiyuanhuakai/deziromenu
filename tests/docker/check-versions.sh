#!/usr/bin/env bash
set -euo pipefail
linux=(0.1.10 0.2.0~alpha.1 0.2.0~alpha.2 0.2.0~alpha.10 0.2.0~beta.1 0.2.0~beta.10 0.2.0~rc.1 0.2.0~rc.10 0.2.0 0.3.0~alpha.1 0.3.0~beta.2 0.3.0~rc.1 0.3.0~rc.2 0.3.0~rc.3 0.3.0~rc.4 0.3.0)
arch=(0.1.10 0.2.0alpha1 0.2.0alpha2 0.2.0alpha10 0.2.0beta1 0.2.0beta10 0.2.0rc1 0.2.0rc10 0.2.0 0.3.0alpha1 0.3.0beta2 0.3.0rc1 0.3.0rc2 0.3.0rc3 0.3.0rc4 0.3.0)
for (( i=1; i<${#arch[@]}; i++ )); do
    dpkg --compare-versions "${linux[i-1]}" lt "${linux[i]}"
    if command -v vercmp >/dev/null; then test "$(vercmp "${arch[i-1]}" "${arch[i]}")" -lt 0; fi
done
# Ubuntu splits pacman's vercmp executable across packages. Exercise
# the actual libalpm version comparator directly on every image.
/usr/bin/python3 - "${arch[@]}" <<'PY'
import ctypes, ctypes.util, sys
compare=ctypes.CDLL(ctypes.util.find_library("alpm")).alpm_pkg_vercmp
compare.argtypes=[ctypes.c_char_p,ctypes.c_char_p]
compare.restype=ctypes.c_int
for a,b in zip(sys.argv[1:],sys.argv[2:]):
    if compare(a.encode(),b.encode())>=0:
        raise ValueError((a,b))
PY
/usr/bin/python3 - "${linux[@]}" <<'PY'
import rpm, sys
for a,b in zip(sys.argv[1:], sys.argv[2:]):
    if rpm.labelCompare(('0',a,'1'),('0',b,'1')) >= 0:
        raise ValueError((a,b))
PY
echo "dpkg, RPM and pacman ordering OK, $(go run ./scripts/version.go -format linux) / $(go run ./scripts/version.go -format arch)"
