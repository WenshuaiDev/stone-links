"""Deterministic offline fixtures. Both contain raster data, not padded file headers."""

from pathlib import Path
from random import Random
from struct import pack
from sys import argv
from zipfile import ZIP_DEFLATED, ZipFile
from zlib import compress, crc32


def png(width=2000, height=1390):
    def chunk(tag, content):
        return pack(">I", len(content)) + tag + content + pack(">I", crc32(tag + content))
    random = Random(233)
    lines = b"".join(b"\x00" + random.randbytes(3 * width) for _ in range(height))
    data = (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", compress(lines, 1)) + chunk(b"IEND", b""))
    return data


def pdf(width=3200, height=2184, pages=1, target=20 << 20):
    pixels = Random(234).randbytes(3 * width * height)
    draw = b"q 800 0 0 546 0 0 cm /Photo Do Q\n"
    body = bytearray(b"%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
    offsets = []
    for record in [
        b"<< /Type /Catalog /Pages 2 0 R >>",
        b"<< /Type /Pages /Kids [%s] /Count %d >>" % (b" ".join(b"%d 0 R" % (5 + i) for i in range(pages)), pages),
        b"<< /Type /XObject /Subtype /Image /Width %d /Height %d "
        b"/ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n" % (width, height, len(pixels))
        + pixels + b"\nendstream",
        b"<< /Length %d >>\nstream\n" % len(draw) + draw + b"endstream",
        *(b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 800 %d] "
          b"/Resources << /XObject << /Photo 3 0 R >> >> /Contents 4 0 R >>" % (546 + 20 * i)
          for i in range(pages)),
    ]:
        offsets.append(len(body))
        body.extend(b"%d 0 obj\n" % len(offsets) + record + b"\nendobj\n")
    count = len(offsets) + 1
    index = b"xref\n0 %d\n0000000000 65535 f \n" % count + b"".join(b"%010d 00000 n \n" % n for n in offsets)
    index += b"trailer\n<< /Size %d /Root 1 0 R >>\n" % count + b"startxref\n%08d\n%%%%EOF\n"
    position = target - len(index % 0)
    body.extend(b" " * (position - len(body)))
    body.extend(index % position)
    assert len(body) == target and body.endswith(b"%%EOF\n")
    return body


def docx(path):
    with ZipFile(path, "w", ZIP_DEFLATED) as archive:
        archive.writestr("[Content_Types].xml", """<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
          <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
          <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
        </Types>""")
        archive.writestr("_rels/.rels", """<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
          <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
        </Relationships>""")
        archive.writestr("word/document.xml", """<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
          <w:body><w:p><w:r><w:t>Stone Links</w:t></w:r></w:p></w:body>
        </w:document>""")


if argv[1:] == ["create"]:
    base = Path("/fixture")
    (base / "material-20m.pdf").write_bytes(pdf())
    picture = png()
    assert 7.9 * 1024 * 1024 < len(picture) <= 8 << 20
    (base / "material-8m.png").write_bytes(picture)
    (base / "material-preview.pdf").write_bytes(pdf(264, 190, 2, 160 << 10))
    (base / "material-small.png").write_bytes(png(240, 128))
    docx(base / "material.docx")
