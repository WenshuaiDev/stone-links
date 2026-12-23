"""Stream 'docker image save' of a single production image to this program. Prints counts only."""
import io,json,re,sys,tarfile
archive=tarfile.open(fileobj=io.BytesIO(sys.stdin.buffer.read()))
manifest,=json.load(archive.extractfile('manifest.json'))
bad_name=re.compile(r'(^|/)(\.env(\..+)?|.*\.(key|p12|pfx|jks)|id_rsa|id_ed25519|.*(swagger|openapi).*|dump.*\.sql)$',re.I)
bad_data=re.compile(rb'-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----|postgres(?:ql)?://[a-zA-Z0-9_.-]+:[^\s\x00]+@|\$argon2id\$v=19\$m=19456,t=2,p=1\$[a-zA-Z0-9+/]{22}\$[a-zA-Z0-9+/]{43}')
total=0
for n,name in enumerate(manifest['Layers']):
 with tarfile.open(fileobj=archive.extractfile(name),mode='r:*') as layer:
  count=0
  for f in layer:
   if bad_name.search(f.name):raise RuntimeError("sensitive or prohibited path")
   if f.isfile():
    if bad_data.search(layer.extractfile(f).read()):raise RuntimeError("sensitive bytes")
    count+=1
  print("layer",n+1,name,"regular files",count)
  total+=count
assert total>0
print('PASS',manifest['RepoTags'],'layers',len(manifest['Layers']),'files',total)
