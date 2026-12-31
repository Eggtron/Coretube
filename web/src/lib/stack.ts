// Merges neighbouring video frames into one cleaner picture. What moved between
// them is followed block by block; what does not fit is left out, so that
// moving things do not leave ghosts.

type Plane = { d: Uint8Array; w: number; h: number }
type Flow = { x: Float32Array; y: Float32Array; w: number; h: number }

const BLOCK = 16, STRIDE = 8, LEVELS = 4

function luma(p: Uint8ClampedArray, w: number, h: number): Plane {
  const d = new Uint8Array(w * h)
  for (let i = 0, j = 0; i < d.length; i++, j += 4) d[i] = (p[j] * 54 + p[j + 1] * 183 + p[j + 2] * 19 + 128) >> 8
  return { d, w, h }
}

function half({ d, w, h }: Plane): Plane {
  const W = w >> 1, H = h >> 1, o = new Uint8Array(W * H)
  for (let y = 0; y < H; y++) for (let x = 0; x < W; x++) {
    const i = y * 2 * w + x * 2
    o[y * W + x] = (d[i] + d[i + 1] + d[i + w] + d[i + w + 1] + 2) >> 2
  }
  return { d: o, w: W, h: H }
}

function pyramid(p: Plane): Plane[] {
  const all = [p]
  while (all.length < LEVELS && Math.min(p.w, p.h) >= BLOCK * 4) all.push((p = half(p)))
  return all
}

/** Where each block of a is found in b. */
function align(a: Plane, b: Plane, from: Flow | null, reach: number, fine: boolean): Flow {
  const { w, h } = a
  const W = Math.max(1, Math.floor((w - BLOCK) / STRIDE) + 1), H = Math.max(1, Math.floor((h - BLOCK) / STRIDE) + 1)
  const f: Flow = { x: new Float32Array(W * H), y: new Float32Array(W * H), w: W, h: H }
  for (let ty = 0; ty < H; ty++) for (let tx = 0; tx < W; tx++) {
    const px = tx * STRIDE, py = ty * STRIDE
    const cost = (dx: number, dy: number, limit: number) => {
      const qx = px + dx, qy = py + dy
      if (qx < 0 || qy < 0 || qx + BLOCK > w || qy + BLOCK > h) return Infinity
      let s = 0
      for (let y = 0; y < BLOCK; y++) {
        let i = (py + y) * w + px, j = (qy + y) * w + qx
        for (let x = 0; x < BLOCK; x++, i++, j++) { const e = a.d[i] - b.d[j]; s += e < 0 ? -e : e }
        if (s > limit) return s
      }
      return s
    }
    let bx = 0, by = 0, best = cost(0, 0, Infinity)
    const seen = (dx: number, dy: number) => {
      if (dx === bx && dy === by) return
      const c = cost(dx, dy, best) + 24 // noise alone must not move a block
      if (c < best) { best = c; bx = dx; by = dy }
    }
    if (from) {
      // The coarser guess, and those around it for blocks on an edge.
      const cx = Math.min(from.w - 1, tx >> 1), cy = Math.min(from.h - 1, ty >> 1)
      for (const [ox, oy] of [[0, 0], [1, 0], [-1, 0], [0, 1], [0, -1]]) {
        const i = Math.min(from.h - 1, Math.max(0, cy + oy)) * from.w + Math.min(from.w - 1, Math.max(0, cx + ox))
        seen(Math.round(from.x[i] * 2), Math.round(from.y[i] * 2))
      }
    }
    const mx = bx, my = by
    for (let dy = -reach; dy <= reach; dy++) for (let dx = -reach; dx <= reach; dx++) seen(mx + dx, my + dy)
    let sx = 0, sy = 0
    if (fine) {
      const c = cost(bx, by, Infinity)
      const part = (l: number, r: number) => {
        const k = l + r - 2 * c
        return l < Infinity && r < Infinity && k > 0 ? Math.max(-0.5, Math.min(0.5, (l - r) / (2 * k))) : 0
      }
      sx = part(cost(bx - 1, by, Infinity), cost(bx + 1, by, Infinity))
      sy = part(cost(bx, by - 1, Infinity), cost(bx, by + 1, Infinity))
    }
    f.x[ty * W + tx] = bx + sx
    f.y[ty * W + tx] = by + sy
  }
  return f
}

/** Mean of the 5×5 pixels around each. */
function smooth(d: Float32Array, w: number, h: number) {
  const t = new Float32Array(d.length), R = 2
  for (let y = 0; y < h; y++) {
    let s = 0
    const at = (x: number) => d[y * w + Math.min(w - 1, Math.max(0, x))]
    for (let x = -R; x <= R; x++) s += at(x)
    for (let x = 0; x < w; x++) { t[y * w + x] = s; s += at(x + R + 1) - at(x - R) }
  }
  for (let x = 0; x < w; x++) {
    let s = 0
    const at = (y: number) => t[Math.min(h - 1, Math.max(0, y)) * w + x]
    for (let y = -R; y <= R; y++) s += at(y)
    for (let y = 0; y < h; y++) { d[y * w + x] = s / 25; s += at(y + R + 1) - at(y - R) }
  }
}

/** Strength of the noise in a picture, from what remains without edges and slopes. */
function noise({ d, w, h }: Plane): number {
  const n = new Uint32Array(4081)
  let c = 0
  for (let y = 1; y < h - 1; y += 2) for (let x = 1; x < w - 1; x += 2) {
    const i = y * w + x
    n[Math.abs(d[i - w - 1] + d[i - w + 1] + d[i + w - 1] + d[i + w + 1] - 2 * (d[i - w] + d[i + w] + d[i - 1] + d[i + 1]) + 4 * d[i])]++
    c++
  }
  let k = 0
  for (c /= 2; k < 4080 && (c -= n[k]) > 0; k++);
  return k / 4.05
}

export class Stack {
  private ref: Plane[]
  private sum: Float32Array
  private weight: Float32Array
  private cut: number // difference from which a spot does not count as the same

  constructor(p: Uint8ClampedArray, private w: number, private h: number) {
    this.ref = pyramid(luma(p, w, h))
    this.cut = 5 * Math.min(14, Math.max(1, noise(this.ref[0])))
    this.sum = new Float32Array(w * h * 3)
    this.weight = new Float32Array(w * h).fill(1)
    for (let i = 0, j = 0; i < p.length; i += 4, j += 3) { this.sum[j] = p[i]; this.sum[j + 1] = p[i + 1]; this.sum[j + 2] = p[i + 2] }
  }

  add(p: Uint8ClampedArray) {
    const { w, h, ref, sum, weight } = this
    const other = pyramid(luma(p, w, h))
    let flow: Flow | null = null
    for (let l = ref.length - 1; l >= 0; l--) flow = align(ref[l], other[l], flow, flow ? 1 : 4, l === 0)
    const f = flow!, r = ref[0].d
    const out = new Float32Array(w * h * 3), diff = new Float32Array(w * h)
    const kx = new Float32Array(4), ky = new Float32Array(4)
    const cubic = (k: Float32Array, t: number) => {
      k[0] = ((-0.5 * t + 1) * t - 0.5) * t
      k[1] = (1.5 * t - 2.5) * t * t + 1
      k[2] = ((-1.5 * t + 2) * t + 0.5) * t
      k[3] = (0.5 * t - 0.5) * t * t
    }
    for (let y = 0; y < h; y++) {
      const gy = Math.min(f.h - 1, Math.max(0, (y - BLOCK / 2 + 0.5) / STRIDE)), y0 = gy | 0, y1 = Math.min(f.h - 1, y0 + 1), fy = gy - y0
      for (let x = 0; x < w; x++) {
        const gx = Math.min(f.w - 1, Math.max(0, (x - BLOCK / 2 + 0.5) / STRIDE)), x0 = gx | 0, x1 = Math.min(f.w - 1, x0 + 1), fx = gx - x0
        const a = y0 * f.w + x0, b = y0 * f.w + x1, c = y1 * f.w + x0, d = y1 * f.w + x1
        const wa = (1 - fx) * (1 - fy), wb = fx * (1 - fy), wc = (1 - fx) * fy, wd = fx * fy
        const sx = x + f.x[a] * wa + f.x[b] * wb + f.x[c] * wc + f.x[d] * wd
        const sy = y + f.y[a] * wa + f.y[b] * wb + f.y[c] * wc + f.y[d] * wd
        const ix = Math.floor(sx), iy = Math.floor(sy)
        let R = 0, G = 0, B = 0
        cubic(kx, sx - ix)
        cubic(ky, sy - iy)
        for (let v = 0; v < 4; v++) {
          const row = Math.min(h - 1, Math.max(0, iy + v - 1)) * w
          for (let u = 0; u < 4; u++) {
            const k = kx[u] * ky[v], j = (row + Math.min(w - 1, Math.max(0, ix + u - 1))) * 4
            R += p[j] * k; G += p[j + 1] * k; B += p[j + 2] * k
          }
        }
        const i = y * w + x
        out[i * 3] = R; out[i * 3 + 1] = G; out[i * 3 + 2] = B
        diff[i] = Math.abs(R * 0.211 + G * 0.715 + B * 0.074 - r[i])
      }
    }
    smooth(diff, w, h)
    let used = 0
    for (let i = 0; i < diff.length; i++) {
      const q = Math.min(1, diff[i] / this.cut)
      used += diff[i] = (1 - q * q) * (1 - q * q)
    }
    used /= diff.length
    if (used < 0.5) return // another scene, or too much has moved
    for (let i = 0; i < diff.length; i++) {
      const k = diff[i]
      weight[i] += k
      sum[i * 3] += out[i * 3] * k; sum[i * 3 + 1] += out[i * 3 + 1] * k; sum[i * 3 + 2] += out[i * 3 + 2] * k
    }
  }

  result(): Uint8ClampedArray<ArrayBuffer> {
    const o = new Uint8ClampedArray(this.weight.length * 4)
    for (let i = 0; i < this.weight.length; i++) {
      const k = 1 / this.weight[i]
      o[i * 4] = this.sum[i * 3] * k; o[i * 4 + 1] = this.sum[i * 3 + 1] * k; o[i * 4 + 2] = this.sum[i * 3 + 2] * k; o[i * 4 + 3] = 255
    }
    return o
  }
}

/**
 * How sharp a picture is. Neighbouring pixels are averaged first, or the hard
 * edges of compression blocks and noise would count as detail.
 */
export function sharpness(p: Uint8ClampedArray, w: number, h: number): number {
  const g = half(luma(p, w, h))
  let s = 0, n = 0
  for (let y = 1; y < g.h - 1; y++) for (let x = 1; x < g.w - 1; x++) {
    const i = y * g.w + x, a = g.d[i + 1] - g.d[i - 1], b = g.d[i + g.w] - g.d[i - g.w]
    s += a * a + b * b
    n++
  }
  return n ? s / n : 0
}

/** Mean difference of two small pictures, large across a cut. */
export function distance(a: Uint8ClampedArray, b: Uint8ClampedArray): number {
  let s = 0
  for (let i = 0; i < a.length; i += 4) s += Math.abs(a[i] - b[i]) + Math.abs(a[i + 1] - b[i + 1]) + Math.abs(a[i + 2] - b[i + 2])
  return s / (a.length * 0.75)
}
