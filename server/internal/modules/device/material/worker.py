"""Stdin-only material validator. Emits bounded, framed JPEG pages to stdout."""

import io
import math
import re
import resource
import struct
import sys
import zipfile

import fitz
import seccomp
from defusedxml import ElementTree
from PIL import Image, ImageOps, JpegImagePlugin, PngImagePlugin, WebPImagePlugin


def check(condition):
    if not condition:
        raise ValueError("invalid material")


# Import codecs before closing the process to filesystem/network access.
# Neither the caller's credentials nor runtime settings are inherited.
resource.setrlimit(resource.RLIMIT_AS, (512 << 20, 512 << 20))
resource.setrlimit(resource.RLIMIT_CPU, (115, 115))
resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
resource.setrlimit(resource.RLIMIT_FSIZE, (0, 0))
import encodings.cp437
Image.init()
rules = seccomp.SyscallFilter(defaction=seccomp.ERRNO(1))
for syscall in (
    "read", "write", "close", "fstat", "newfstatat", "lseek", "ioctl", "fcntl",
    "brk", "mmap", "mremap", "madvise", "munmap", "mprotect", "futex", "getpid",
    "gettid", "getrusage", "getrandom", "clock_gettime", "rt_sigreturn", "rt_sigaction",
    "rt_sigprocmask", "sigaltstack", "exit", "exit_group",
):
    try:
        rules.add_rule(seccomp.ALLOW, syscall)
    except RuntimeError:  # Some legacy ABI calls have no number on ARM64.
        pass
rules.load()
pixel_limit = 25_000_000
Image.MAX_IMAGE_PIXELS = pixel_limit
total_pixels = 0
total_output = 0


def emit(image):
    global total_pixels, total_output
    width, height = image.size
    check(0 < width <= 2048 and 0 < height <= 2048)
    total_pixels += width * height
    check(total_pixels <= 640_000_000)
    buf = io.BytesIO()
    image.convert("RGB").save(buf, "JPEG", quality=85)
    total_output += buf.tell()
    check(total_output <= 64 << 20)
    sys.stdout.buffer.write(struct.pack(">III", width, height, buf.tell()))
    sys.stdout.buffer.write(buf.getbuffer())


def picture(data, mime):
    check(len(data) <= 8 << 20)
    kind = mime.split("/")[1].upper()
    check(kind in ("JPEG", "PNG", "WEBP"))
    # A single stored image must consume the entire input.
    if kind == "JPEG":
        check(data.endswith(b"\xff\xd9"))
    if kind == "PNG":
        check(data.endswith(b"IEND\xaeB`\x82"))
    if kind == "WEBP":
        check(struct.unpack_from("<I", data, 4)[0] + 8 == len(data))
    with Image.open(io.BytesIO(data), formats=[kind]) as probe:
        check(probe.size[0] * probe.size[1] <= pixel_limit)
        check(getattr(probe, "n_frames", 1) == 1)
        probe.verify()
    with Image.open(io.BytesIO(data), formats=[kind]) as image:
        image.thumbnail((2048, 2048))
        emit(ImageOps.exif_transpose(image))


def pdf(data):
    check(data.startswith(b"%PDF-") and data.rstrip().endswith(b"%%EOF"))
    with fitz.open(stream=data, filetype="pdf") as doc:
        check(not doc.is_repaired and not doc.needs_pass and not doc.is_encrypted)
        check(doc.xref_get_key(-1, "Encrypt")[0] == "null")
        check(0 < doc.page_count <= 300 and doc.embfile_count() == 0)
        check(doc.xref_length() <= 100_000)
        active = re.compile(
            r"/(?:JavaScript|JS|Launch|EmbeddedFile|OpenAction|AA|RichMedia|"
            r"XFA|SubmitForm|ImportData|GoToR|Movie|Sound|Rendition)\b", re.I
        )
        for ref in range(1, doc.xref_length()):
            check(not active.search(doc.xref_object(ref)))
        for page in doc:
            longest = max(page.rect.width, page.rect.height)
            check(math.isfinite(longest) and 0 < longest <= 100_000)
            scale = min(2.5, 2047 / longest)
            pix = page.get_pixmap(matrix=fitz.Matrix(scale, scale), alpha=False)
            emit(Image.frombytes("RGB", (pix.width, pix.height), pix.samples))
            fitz.TOOLS.store_shrink(100)


def office(data, mime):
    word = mime.endswith("wordprocessingml.document")
    main = "word/document.xml" if word else "xl/workbook.xml"
    root = "document" if word else "workbook"
    content_type = mime + ".main+xml"
    check(data.startswith(b"PK\x03\x04"))
    with zipfile.ZipFile(io.BytesIO(data)) as z:
        info = z.infolist()
        names = set(z.namelist())
        check(len(names) == len(info) <= 4096)
        check({"[Content_Types].xml", "_rels/.rels", main} <= names)
        check(sum(i.file_size for i in info) <= 64 << 20)
        declared = relationship = False
        for entry in info:
            name = entry.filename.lower()
            check(not entry.flag_bits & 1 and not name.startswith(("/", "\\")))
            check("\\" not in name and ".." not in name.split("/"))
            check(not re.search(r"vba|macrosheet|activex|embedding|externallink|customui|oleobject|\.bin$", name))
            if entry.is_dir():
                continue
            buf = z.read(entry)
            if not name.endswith((".xml", ".rels")):
                check(name.endswith((".png", ".jpg", ".jpeg", ".gif", ".bmp", ".emf", ".wmf", ".tif", ".tiff")))
                continue
            for _, e in ElementTree.iterparse(io.BytesIO(buf), forbid_dtd=True):
                tag = e.tag.rsplit("}", 1)[-1]
                lower = tag.lower()
                check(lower not in ("oleobject", "script", "dde", "ddelink", "control", "externalreference"))
                if tag == "Relationship":
                    target = e.get("Target", "")
                    check(e.get("TargetMode", "Internal").lower() == "internal")
                    check(not re.match(r"(?:[a-zA-Z][\w+.-]*:|[/\\]{2})", target.strip()))
                    if name == "_rels/.rels" and target.lstrip("/") == main:
                        relationship = True
                if name == "[content_types].xml":
                    ct = e.get("ContentType", "")
                    check(not re.search("vba|macro|activex|script|oleobject", ct, re.I))
                    if e.get("PartName") == "/" + main and ct == content_type:
                        declared = True
                if lower in ("f", "instrtext", "fldsimple"):
                    check(not re.search(r"WEBSERVICE|HYPERLINK|DDE|INCLUDETEXT|INCLUDEPICTURE|https?://|\|", (e.text or "") + str(e.attrib), re.I))
                e.clear()
            if entry.filename == main:
                check(tag == root)
        check(declared and relationship)


mime = sys.argv[1]
source = sys.stdin.buffer.read((20 << 20) + 1)
check(0 < len(source) <= 20 << 20)
if mime.startswith("image/"):
    picture(source, mime)
elif mime == "application/pdf":
    pdf(source)
else:
    office(source, mime)
sys.stdout.buffer.write(bytes(12) + struct.pack(">I", resource.getrusage(resource.RUSAGE_SELF).ru_maxrss))
