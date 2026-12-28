"""Check that the plugin manifests, the setup skill and the server entry agree."""
import json
import re
from pathlib import Path

skill = Path("skills/codeveloce-mcp-setup/SKILL.md")
assert skill.read_text().startswith("---\nname: codeveloce-mcp-setup\n")
for script in ("install-release.sh", "install-release.ps1"):
    assert (skill.parent / "scripts" / script).is_file(), script


def load(path):
    return json.loads(Path(path).read_text())


codex = load(".codex-plugin/plugin.json")
claude = load(".claude-plugin/plugin.json")
market = load(".claude-plugin/marketplace.json")["plugins"][0]
registry = load("server.json")
assert codex["skills"] == "./skills/"

versions = {
    ".codex-plugin/plugin.json": codex["version"],
    ".claude-plugin/plugin.json": claude["version"],
    ".claude-plugin/marketplace.json": market["version"],
    "server.json": registry["version"],
    "server.json packages": registry["packages"][0]["version"],
}

# The plugin starts the server through npx, so it works without a binary on
# PATH. The version is exact: the plugin directory refuses a range or @latest,
# and an installed plugin must not change what it runs.
server = load(".mcp.json")["mcpServers"]["codeveloce"]
assert server["command"] == "npx", server["command"]
package = load("npm/config.json")["name"]
pins = [m.group(1) for a in server["args"] if (m := re.fullmatch(re.escape(package) + r"@(\d+\.\d+\.\d+)", a))]
assert len(pins) == 1, f"expected one {package}@x.y.z in {server['args']}"
versions[".mcp.json"] = pins[0]
assert "--auto-install-lsp" in server["args"]

# The GitHub Action runs the same release it is tagged with.
action = re.search(r"npm package to run\.\n\s+default: '([^']+)'", Path("action.yml").read_text())
assert action, "action.yml has no default version"
versions["action.yml"] = action[1]

assert len(set(versions.values())) == 1, versions

icon = Path(".claude-plugin/icon.png").read_bytes()
width, height = int.from_bytes(icon[16:20], "big"), int.from_bytes(icon[20:24], "big")
assert icon[:8] == b"\x89PNG\r\n\x1a\n" and width == height and 512 <= width <= 2048, (width, height)
print("packaging ok", versions[".mcp.json"])
