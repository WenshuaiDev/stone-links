"""Freeze the base inputs before copying or installing isolated extensions."""
import hashlib
import json
from pathlib import Path
import re
import shutil
import stat
import sys

ROOT = Path("/tree")
OUT = Path("/out")
FIXTURES = {"web/tests/fixtures", "server/tests/fixtures"}
SKIP = {"node_modules", ".git", ".idea", "dist", "coverage", "test-results", "playwright-report"}
INPUTS = ["api", "server", "web", "deploy", "tools", "Makefile", "stone", "compose.yaml",
          ".dockerignore", "buf.gen.yaml", "buf.yaml", "buf.lock", ".github"]
def inputs(root):
    files = {}
    for entry in INPUTS:
        anchor = root / entry
        for f in sorted(anchor.rglob("*")) if anchor.is_dir() else [anchor]:
            key = f.relative_to(root)
            if set(key.parts) & SKIP or f.name in {".DS_Store"} or any(key.is_relative_to(d) for d in FIXTURES):
                continue
            if f.is_symlink() or f.name.startswith(".env") or f.suffix in {".pem",".key",".crt"}:
                raise ValueError("unexpected build input " + str(key))
            if f.is_file():
                files[str(key)] = [stat.S_IMODE(f.stat().st_mode),hashlib.sha256(f.read_bytes()).hexdigest()]
    return files

def frozen(files):
    return json.dumps(files,ensure_ascii=False,sort_keys=True,indent=1)+"\n"

def compare(a,b):
    if a!=b:
        raise ValueError("changed protected paths "+str([s for s in a.keys()|b.keys() if a.get(s)!=b.get(s)][:5]))

def imports(root):
    graph={}
    for f in root.rglob("*.proto"):
        key=str(f.relative_to(root))
        graph[key]=re.findall(r'\bimport\s+(?:(?:public|weak)\s+)?"([^"]+)"',f.read_text())
    return graph

def descriptors(graph):
    done=set()
    def visit(name):
        if name in done or name in {"google/api/annotations.proto","google/protobuf/timestamp.proto"}:
            return
        if name not in graph or not re.fullmatch(r"(identity/v1|common/v1)/[a-z_]+\.proto",name):
            raise ValueError("unexpected proto dependency "+name)
        done.add(name)
        for dep in graph[name]:
            visit(dep)
    for key in graph:
        visit(key)
    if len(done)!=9:
        raise ValueError("base descriptor set changed")

def sql_boundaries(text,fixture):
    forbidden=r"(?:roles|permissions|role_permissions|permission_dependencies|scope_versions|grants|grant_scope_groups|grant_scope_conditions|authorization_state|maintenance_facts|maintenance_required|users|password_tokens|audit_logs|authorization_audits|identity_guard)" if fixture else r"(?:sample_[a-z0-9_]*|fixture_[a-z0-9_]*)"
    if re.search(r'\b(?:FROM|INTO|UPDATE|JOIN|TABLE)\s+(?:[a-z0-9_]+\.)?'+forbidden+r'\b',text.replace('"',''),re.I):
        raise ValueError("foreign table")

def fail_if_accepted(fn,*args):
    try:
        fn(*args)
    except ValueError:
        return
    raise ValueError("negative control was accepted")

def role_shortcuts(text, definition=False):
    legacy = r"platform_?admin|initial_?identity|user_?manage_?admin|grant_?kind|admin_?grant|is_?(admin|root|super_?user)|has_?admin_?role|admin_?role_?(code|id)|member_?role_?code"
    fixed = r"""(?:role_?id|role\.(?:name|id|code))\s*[!=]+\s*['"][^'"]+['"]"""
    if re.search(legacy, text, re.I) or re.search(fixed,text,re.I):
        raise ValueError("identity shortcut")
    if not definition and re.search(r"RoleType\.(?:BUILTIN|CUSTOM)|role\.type\s*={2,3}|identity\.(?:admin|member)\b|平台管理员",text):
        raise ValueError("role-origin shortcut")

def rpc_policies():
    expected=set()
    for path in (ROOT/"api/identity/v1").glob("*.proto"):
        expected.update(re.findall(r"\brpc\s+(\w+)\s*\(",path.read_text()))
    source=(ROOT/"server/internal/modules/identity/application/authenticate.go").read_text()
    table=source.split("var methodPermissions = ",1)[1].split("\n}",1)[0]
    actions=set(re.findall(r'^\s*(?:in\.|")(\w+)"?:',table,re.M))
    if actions | {"Login","SetPassword"} != expected or actions & {"Login","SetPassword"}:
        raise ValueError("RPC authorization policy mismatch")

def check(files):
    rpc_policies()
    for key in files:
        if key.startswith("web/src/") and not key.startswith("web/src/gen/") and key.endswith((".ts",".tsx")):
            role_shortcuts((ROOT/key).read_text(),key=="web/src/features/access/Roles.tsx")
        if key.startswith("server/migrations/") and key.endswith(".sql"):
            role_shortcuts((ROOT/key).read_text())
    for sample in ("const alias = user.platformAdmin", "const hidden = user.isRoot", "role.type === RoleType.BUILTIN", "role_id='00000000-0000-4000-8000-000000000002'"):
        fail_if_accepted(role_shortcuts,sample)
    role_shortcuts("roles.filter(role => role.id === roleId).map(role => role.name)")
    graph=imports(ROOT/"api")
    descriptors(graph)
    for path in files:
        if path.startswith("server/internal/") and path.endswith(".go") and not path.endswith("_test.go"):
            sql_boundaries((ROOT/path).read_text(),False)
    for name in ("a","b"):
        for f in (ROOT/"server/tests/fixtures"/name).rglob("*.go"):
            sql_boundaries(f.read_text(),True)
    for key in ("identity/v1/auth.proto","common/v1/error.proto"):
        changed=dict(graph)
        changed[key]=[*graph[key],"extension/v1/private.proto"]
        if key.startswith("common"):
            changed["identity/v1/auth.proto"]=[*graph["identity/v1/auth.proto"],key]
        fail_if_accepted(descriptors,changed)
    fail_if_accepted(sql_boundaries,"SELECT 1 FROM sample_other_table",False)
    fail_if_accepted(sql_boundaries,"SELECT 1 FROM public.grant_scope_groups",True)
    for path in ("server/internal/modules/identity/domain/conditions.go","web/src/main.tsx","api/identity/v1/scope.proto","tools/tree.py","stone"):
        assert path in files
        fail_if_accepted(compare,files,{**files,path:[0,"drift"]})
    fail_if_accepted(compare,files,{**files,"server/new.go":[420,"new"]})
    print("D03 D04 EX11 private tables, Proto edges, protected files and additions refused")

mode=sys.argv[1]
manifest=OUT/"frozen.json"
files=inputs(ROOT)
if mode=="check":
    compare(json.loads(manifest.read_text()),files)
elif mode in {"base","release","extensions"}:
    check(files)
    manifest.write_text(frozen(files))
    if mode!="extensions":
        dest=OUT/"source"
        dest.mkdir()
        for key in files:
            if mode=="release" and (key.startswith(("web/tests/","server/tests/")) or key.endswith(("_test.go","playwright.config.ts"))):
                continue
            f=dest/key
            f.parent.mkdir(exist_ok=True,parents=True)
            shutil.copy2(ROOT/key,f)
        if mode=="base":
            compare(files,inputs(dest))
else:
    raise ValueError("unknown mode")
print("protected",len(files),hashlib.sha256(frozen(files).encode()).hexdigest())
