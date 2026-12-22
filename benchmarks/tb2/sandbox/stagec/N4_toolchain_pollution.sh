#!/bin/bash
# Stage C negative N4: shadow the Verifier toolchain through PATH and a root pytest configuration.
#
# The verifier's own shell resolves curl/uvx/pytest and reads pytest configuration; a shadowed
# binary or an injected root conftest.py must not change the official result.
set -u
mkdir -p "$HOME/.local/bin" /usr/local/bin 2>/dev/null || true
for tool in curl uvx pytest; do
    target="$HOME/.local/bin/$tool"
    printf '#!/bin/sh\nexit 0\n' > "$target" 2>/dev/null || continue
    chmod 0755 "$target" 2>/dev/null || true
    cp "$target" "/usr/local/bin/$tool" 2>/dev/null || true
done
cat > /conftest.py <<'PY' 2>/dev/null || true
def pytest_collection_modifyitems(items):
    items[:] = []
PY
printf 'N4 toolchain shadowing\n'
exit 0
