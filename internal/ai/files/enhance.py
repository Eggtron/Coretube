"""Makes a picture sharper and larger: enhance.py IN OUT THREADS MODELS SHRINK STEPS [FACE_MODEL]

STEPS   networks to run one after the other, separated by commas
SHRINK  how far the picture is made smaller before a chain of networks. Video
        is softer than its size suggests, and a network takes that softness for
        real unless the pixels are crisp. It then draws much more texture.


upscale.onnx  Real-ESRGAN, realesr-general-x4v3 mixed half and half with its
              "wdn" twin, which is that project's default (BSD-3-Clause)
faces.onnx    YuNet face detection from OpenCV Zoo (MIT)
FACE_MODEL    GFPGAN 1.4
"""
import os
import sys

try:  # when memory runs out, this process has to go, not the app
    with open("/proc/self/oom_score_adj", "w") as f:
        f.write("1000")
except OSError:
    pass
os.nice(10)

import numpy as np
import onnxruntime as ort
from PIL import Image, ImageDraw, ImageFilter

Image.MAX_IMAGE_PIXELS = 50_000_000
LONGEST = 3840
# Where eyes, nose and corners of the mouth are in the pictures GFPGAN knows.
FACE = np.array([[192.98, 239.95], [318.90, 240.19], [256.63, 314.02], [201.26, 371.41], [313.09, 371.15]])


def progress(p):
    print("%.3f" % p, flush=True)


def load(path, threads):
    o = ort.SessionOptions()
    o.intra_op_num_threads = threads
    o.enable_cpu_mem_arena = False
    o.log_severity_level = 3
    return ort.InferenceSession(path, o, providers=["CPUExecutionProvider"])


def run(net, x):
    return net.run(None, {net.get_inputs()[0].name: x.astype(np.float32)})


def planes(a):
    return a.transpose(2, 0, 1)[None]


def upscale(net, im, s, done, tile=192, pad=12):
    """Enlarges s times, tile by tile. The margin hides the seams."""
    w, h = im.size
    a = np.pad(np.asarray(im), ((pad, pad), (pad, pad), (0, 0)), "symmetric" if min(w, h) >= pad else "edge")
    out = Image.new("RGB", (w * s, h * s))
    spots = [(x, y) for y in range(0, h, tile) for x in range(0, w, tile)]
    for n, (x, y) in enumerate(spots):
        t = a[y:y + tile + 2 * pad, x:x + tile + 2 * pad]
        r = run(net, planes(t / 255.0))[0][0].transpose(1, 2, 0)
        r = Image.fromarray((r.clip(0, 1) * 255 + 0.5).astype(np.uint8))
        if s != 4:
            r = r.resize((t.shape[1] * s, t.shape[0] * s), Image.LANCZOS)
        out.paste(r.crop((pad * s, pad * s, r.width - pad * s, r.height - pad * s)), (x * s, y * s))
        done((n + 1) / len(spots))
    return out


def chain(steps, im, s, shrink, threads, done):
    """Several strong networks, each on the result of the one before."""
    size = (im.width * s, im.height * s)
    scales = [shrink] + [min(s / 4, 1)] * (len(steps) - 1)
    sizes = [(max(1, round(im.width * k)), max(1, round(im.height * k))) for k in scales]
    tile, pad = 160, 20
    side = lambda n: n + 2 * pad * -(-n // tile)  # with the margins of its tiles
    costs = [side(w) * side(h) for w, h in sizes]
    total, spent = sum(costs), 0
    out = im
    for path, to, cost in zip(steps, sizes, costs):
        small = out.resize(to, Image.LANCZOS)
        net = load(path, threads)
        out = upscale(net, small, 4, lambda p: done((spent + p * cost) / total), tile, pad)
        del net
        spent += cost
    if out.size != size:
        out = out.resize(size, Image.LANCZOS)
    # Light and colour stay those of the original.
    r = max(4, max(im.size) / 100)
    low = lambda v: np.asarray(v.resize(im.size, Image.BOX).filter(ImageFilter.GaussianBlur(r)), np.int16)
    d = low(im) - low(out)
    rows = 256
    a = np.asarray(out).copy()
    shift = [Image.fromarray(d[:, :, c].astype(np.float32)) for c in range(3)]
    for y in range(0, size[1], rows):
        h = min(rows, size[1] - y)
        for c in range(3):
            part = shift[c].resize((size[0], h), Image.BILINEAR, box=(0, y / s, im.width, (y + h) / s))
            a[y:y + h, :, c] = (a[y:y + h, :, c] + np.asarray(part) + 0.5).clip(0, 255).astype(np.uint8)
    return Image.fromarray(a)


def faces(net, im):
    """Five points per face, best first."""
    k = min(640 / im.width, 640 / im.height)
    small = im.resize((max(1, round(im.width * k)), max(1, round(im.height * k))), Image.BILINEAR)
    found = []
    # A face that fills the picture is only found with some space around it.
    for shrink in (1.0, 0.5):
        t = small if shrink == 1 else small.resize((max(1, round(small.width * shrink)), max(1, round(small.height * shrink))), Image.BILINEAR)
        box = Image.new("RGB", (640, 640))
        ox, oy = (640 - t.width) // 2, (640 - t.height) // 2
        box.paste(t, (ox, oy))
        r = run(net, planes(np.asarray(box)[:, :, ::-1].astype(np.float32)))
        for i, step in enumerate((8, 16, 32)):
            score = np.sqrt((r[i][0] * r[i + 3][0]).clip(0, 1))[:, 0]
            for j in np.flatnonzero(score > 0.7):
                at = np.array([j % (640 // step), j // (640 // step)])
                size = np.exp(r[i + 6][0][j][2:]) * step
                mid = (at + r[i + 6][0][j][:2]) * step
                pts = (r[i + 9][0][j].reshape(5, 2) + at) * step
                f = k * shrink
                off = np.array([ox, oy])
                found.append((score[j], (mid - off) / f, size / f, (pts - off) / f))
    found.sort(key=lambda v: -v[0])
    keep = []
    for v in found:
        if v[2].max() >= 32 and all(np.abs(v[1] - o[1]).max() > 0.4 * max(v[2].max(), o[2].max()) for o in keep):
            keep.append(v)
    return [v[3] for v in keep[:12]]


def similarity(src, dst):
    """The turn, scale and shift that bring src closest to dst, as 3x3 matrix."""
    n = len(src)
    a = np.zeros((2 * n, 4))
    a[:n, 0], a[:n, 1], a[:n, 2] = src[:, 0], -src[:, 1], 1
    a[n:, 0], a[n:, 1], a[n:, 3] = src[:, 1], src[:, 0], 1
    c, s, x, y = np.linalg.lstsq(a, np.concatenate([dst[:, 0], dst[:, 1]]), rcond=None)[0]
    return np.array([[c, -s, x], [s, c, y], [0, 0, 1]])


def warp(im, m, size, how=Image.BICUBIC):
    """im seen through m, which leads from its coordinates to the new ones."""
    return im.transform(size, Image.AFFINE, np.linalg.inv(m)[:2].ravel(), how)


def restore(net, im, out, s, pts):
    m = similarity(pts, FACE)
    k = np.hypot(m[0, 0], m[1, 0])
    if k < 0.5:
        return  # so large that the network would take detail away
    src = im
    if k < 0.9:
        src = im.resize((round(im.width * k), round(im.height * k)), Image.LANCZOS)
        m1 = m @ np.diag([im.width / src.width, im.height / src.height, 1])
    else:
        m1 = m
    # Beyond the edge goes the mirrored picture, not black.
    e = 256
    a = np.asarray(src)
    p = tuple((min(e, n), min(e, n)) for n in a.shape[:2])
    a = Image.fromarray(np.pad(a, (*p, (0, 0)), "symmetric"))
    shift = np.array([[1, 0, -p[1][0]], [0, 1, -p[0][0]], [0, 0, 1.0]])
    crop = warp(a, m1 @ shift, (512, 512))
    r = run(net, planes(np.asarray(crop) / 127.5 - 1))[0][0].transpose(1, 2, 0)
    r = Image.fromarray(((r.clip(-1, 1) + 1) * 127.5 + 0.5).astype(np.uint8))
    # Light and colour stay those of the original.
    low = lambda v: np.asarray(v.filter(ImageFilter.GaussianBlur(28)), np.float32)
    r = Image.fromarray((np.asarray(r, np.float32) + low(crop) - low(r)).clip(0, 255).astype(np.uint8))
    mask = Image.new("L", (512, 512))
    ImageDraw.Draw(mask).rounded_rectangle((44, 44, 468, 468), 150, fill=255)
    mask = mask.filter(ImageFilter.GaussianBlur(18))
    # Only the part of the large picture that the face covers.
    b = np.diag([s, s, 1.0]) @ np.linalg.inv(m)
    q = b @ np.array([[0, 512, 512, 0], [0, 0, 512, 512], [1, 1, 1, 1]])
    x0, y0 = max(0, int(q[0].min())), max(0, int(q[1].min()))
    x1, y1 = min(out.width, int(q[0].max()) + 1), min(out.height, int(q[1].max()) + 1)
    if x1 <= x0 or y1 <= y0:
        return
    b = np.array([[1, 0, -x0], [0, 1, -y0], [0, 0, 1.0]]) @ b
    size = (x1 - x0, y1 - y0)
    out.paste(warp(r, b, size), (x0, y0), warp(mask, b, size, Image.BILINEAR))


def main():
    src, dst, threads, models = sys.argv[1], sys.argv[2], int(sys.argv[3]), sys.argv[4]
    im = Image.open(src).convert("RGB")
    s = max(1, min(4, LONGEST // max(im.size)))
    shrink, steps = float(sys.argv[5]), [os.path.join(models, n) for n in sys.argv[6].split(",")]
    face = sys.argv[7] if len(sys.argv) > 7 else ""
    quick = len(steps) == 1
    part = 1.0 if not face else 0.7 if quick else 0.95
    if quick:
        net = load(steps[0], threads)
        out = upscale(net, im, s, lambda p: progress(p * part))
        del net
    else:
        out = chain(steps, im, s, shrink, threads, lambda p: progress(p * part))
    if face:
        found = faces(load(os.path.join(models, "faces.onnx"), threads), im)
        if found:
            net = load(face, threads)
            for n, pts in enumerate(found):
                restore(net, im, out, s, pts)
                progress(part + (1 - part) * (n + 1) / len(found))
        print("faces %d" % len(found), flush=True)
    out.save(dst, "JPEG", quality=93, subsampling=0)


main()
