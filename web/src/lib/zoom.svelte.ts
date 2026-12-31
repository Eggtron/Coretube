/** Pinch, drag, wheel and double tap for a picture or video in a box. */
export class Zoom {
  static MAX = 16
  // Sizes of the box and of the picture itself.
  sw = $state(0)
  sh = $state(0)
  vw = $state(0)
  vh = $state(0)
  private raw = $state({ z: 1, x: 0, y: 0 })
  readonly fit = $derived(this.vw && this.vh ? Math.min(this.sw / this.vw, this.sh / this.vh) : 0)
  readonly bw = $derived(this.vw * this.fit)
  readonly bh = $derived(this.vh * this.fit)
  // Always covers the box or sits in its middle, also after turning the phone.
  readonly view = $derived({ z: this.raw.z, x: keep(this.raw.x, this.bw * this.raw.z, this.sw), y: keep(this.raw.y, this.bh * this.raw.z, this.sh) })
  readonly zoomed = $derived(this.view.z > 1.01)
  readonly transform = $derived(`translate(${this.view.x}px, ${this.view.y}px) scale(${this.view.z})`)

  private box!: HTMLElement
  private fingers = new Map<number, { x: number; y: number }>()
  private tapped = { t: 0, x: 0, y: 0 }
  private travelled = 0

  to(z: number, px = this.sw / 2, py = this.sh / 2) {
    z = Math.min(Zoom.MAX, Math.max(1, z))
    const v = this.view, k = z / v.z
    this.raw = { z, x: px - (px - v.x) * k, y: py - (py - v.y) * k }
  }

  /** The part in view, in the picture's own pixels. */
  area() {
    const { vw, vh, view: v } = this
    if (!this.zoomed) return { x: 0, y: 0, w: vw, h: vh }
    const s = this.fit * v.z
    const x = Math.max(0, Math.round(-v.x / s)), y = Math.max(0, Math.round(-v.y / s))
    return { x, y, w: Math.max(1, Math.min(vw - x, Math.round(this.sw / s))), h: Math.max(1, Math.min(vh - y, Math.round(this.sh / s))) }
  }

  /** For use:zoom.attach on the box. */
  attach = (el: HTMLElement) => {
    this.box = el
    const on: [string, (e: any) => void][] = [['pointerdown', this.down], ['pointermove', this.move], ['pointerup', this.up], ['pointercancel', this.up], ['wheel', this.wheel]]
    for (const [n, f] of on) el.addEventListener(n, f, { passive: false })
    return { destroy: () => on.forEach(([n, f]) => el.removeEventListener(n, f)) }
  }

  private local(e: PointerEvent | WheelEvent) {
    const r = this.box.getBoundingClientRect()
    return { x: e.clientX - r.left, y: e.clientY - r.top }
  }
  private grip() {
    const [a, b = a] = [...this.fingers.values()]
    return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, d: Math.hypot(a.x - b.x, a.y - b.y) }
  }
  private down = (e: PointerEvent) => {
    if (e.button) return
    this.box.setPointerCapture(e.pointerId)
    if (!this.fingers.size) this.travelled = 0
    this.fingers.set(e.pointerId, this.local(e))
    if (this.fingers.size > 1) this.travelled = 99
  }
  private move = (e: PointerEvent) => {
    if (!this.fingers.has(e.pointerId) || this.fingers.size > 2) return
    const a = this.grip()
    this.fingers.set(e.pointerId, this.local(e))
    const b = this.grip(), v = this.view
    this.travelled += Math.hypot(b.x - a.x, b.y - a.y)
    const z = a.d > 10 && b.d > 10 ? Math.min(Zoom.MAX, Math.max(1, v.z * (b.d / a.d))) : v.z
    const k = z / v.z
    this.raw = { z, x: b.x - (a.x - v.x) * k, y: b.y - (a.y - v.y) * k }
  }
  private up = (e: PointerEvent) => {
    if (!this.fingers.delete(e.pointerId) || e.type !== 'pointerup' || this.travelled > 10) return
    const p = this.local(e), t = e.timeStamp
    if (t - this.tapped.t < 320 && Math.hypot(p.x - this.tapped.x, p.y - this.tapped.y) < 40) {
      this.to(this.zoomed ? 1 : 3, p.x, p.y)
      this.tapped.t = 0
    } else this.tapped = { t, ...p }
  }
  private wheel = (e: WheelEvent) => {
    e.preventDefault()
    const p = this.local(e)
    this.to(this.view.z * Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.002)), p.x, p.y)
  }
}

const keep = (at: number, size: number, room: number) => (size <= room ? (room - size) / 2 : Math.min(0, Math.max(room - size, at)))
