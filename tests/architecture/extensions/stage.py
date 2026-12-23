"""Stage real product inputs and only the requested verification fixtures."""
from pathlib import Path
import shutil
import sys

source = Path("/tree")
dest = Path("/work")
selection = sys.argv[1]
if selection not in {"product", "a", "b", "both", "retired"}:
    raise ValueError("unknown fixture set")


def copy(name, *exclude):
    target = dest / name
    target.parent.mkdir(exist_ok=True, parents=True)
    item = source / name
    if item.is_dir():
        shutil.copytree(item, target, ignore=shutil.ignore_patterns("*_test.go", "*.key", "*.crt", "*.pem", *exclude))
    else:
        shutil.copy2(item, target)


for key in ("server/go.mod", "server/go.sum", "server/gen", "server/internal", "server/cmd",
            "server/migrations", "deploy/config", "deploy/nginx", "web/src", "web/public",
            "web/index.html", "web/vite.config.ts", "web/tsconfig.json", "api", "buf.gen.yaml",
            "buf.lock", "buf.yaml"):
    copy(key)

if selection != "product":
    fixtures = "server/tests/fixtures"
    enabled = ("a", "b") if selection in {"both", "retired"} else (selection,)
    copy(f"{fixtures}/assembly", "include_*.go")
    copy(f"{fixtures}/support")
    for module in enabled:
        copy(f"{fixtures}/{module}")
        copy(f"{fixtures}/assembly/include_{module}.go")
    if selection == "retired":
        copy(f"{fixtures}/assembly/include_retirement.go")
    disabled = {"a", "b"} - set(enabled)
    if selection != "both":
        disabled.add("both.tsx")
    if selection != "retired":
        disabled.add("retired.tsx")
    copy("web/tests/fixtures", *disabled)
