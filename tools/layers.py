"""Inspect the contents of each saved image layer, including overwritten files."""
import io,json,re,sys,tarfile
manifest=[]
layers={}
scan=re.compile(rb"(?i)sample_[ab]\.|/api/sample_[ab]/|tests/fixtures/|BEGIN (?:RSA |EC )?PRIVATE KEY|postgres://\w+:[^ /\x00]+@")
with tarfile.open(fileobj=sys.stdin.buffer,mode="r|*") as images:
    for entry in images:
        if not entry.isfile():
            continue
        name=entry.name.removeprefix("./")
        data=images.extractfile(entry).read()
        if name=="manifest.json":
            manifest=json.loads(data)
        elif name.endswith("layer.tar") or name.startswith("blobs/"):
            try:
                layer=tarfile.open(fileobj=io.BytesIO(data),mode="r:*")
            except tarfile.ReadError:
                continue
            count=0
            for f in layer:
                if scan.search(f.name.encode()) or f.isfile() and scan.search(layer.extractfile(f).read()):
                    raise SystemExit("forbidden release layer material in "+f.name)
                count+=1
            layers[name]=count
if not manifest or any(not image["Layers"] or any(l not in layers for l in image["Layers"]) for image in manifest):
    raise SystemExit("missing or unreadable layer")
print("P01 P02 P07",len(manifest),"images",len(layers),"layers",sum(layers.values()),"entries")
