from pathlib import Path
import shutil,sys
source=Path('/tree')
dest=Path('/work')
mode=sys.argv[1]
for key in ('server/go.mod','server/go.sum','server/gen','server/internal','server/cmd','server/migrations','deploy','web/src','web/public','web/index.html','web/vite.config.ts','web/tsconfig.json','api','buf.gen.yaml','buf.lock','buf.yaml'):
    target=dest/key
    target.parent.mkdir(exist_ok=True,parents=True)
    item=source/key
    if item.is_dir():
        shutil.copytree(item,target,ignore=shutil.ignore_patterns('*_test.go','*.key','*.crt','*.pem'))
    else:
        shutil.copy2(item,target)
if mode!='base':
    root='server/tests/fixtures'
    for group in ['assembly','support',*(['a','b'] if mode=='both' else [mode])]:
        shutil.copytree(source/root/group,dest/root/group,ignore=shutil.ignore_patterns('include_*.go'))
    for tag in ('a','b') if mode=='both' else [mode]:
        key=f'{root}/assembly/include_{tag}.go'
        shutil.copy2(source/key,dest/key)
    drop=[] if mode=='both' else (['b','both.tsx'] if mode=='a' else ['a','both.tsx'])
    shutil.copytree(source/'web/tests/fixtures',dest/'web/tests/fixtures',ignore=shutil.ignore_patterns(*drop))
