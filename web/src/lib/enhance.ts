const vertex = `#version 300 es
out vec2 uv;
void main() {
  vec2 p = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
  uv = vec2(p.x, 1.0 - p.y);
  gl_Position = vec4(p * 2.0 - 1.0, 0, 1);
}`

// Works on brightness only, so colours never fringe.
const fragment = `#version 300 es
precision highp float;
uniform sampler2D pic;
uniform vec2 size;
uniform float sharp, clear;
in vec2 uv;
out vec4 o;
const vec3 Y = vec3(0.2126, 0.7152, 0.0722);
float at(float x, float y) { return dot(textureLod(pic, uv + vec2(x, y) / size, 0.0).rgb, Y); }
float wide(vec2 d, float lod) { return dot(textureLod(pic, uv + d * exp2(lod) / size, lod).rgb, Y); }
void main() {
  vec3 c = textureLod(pic, uv, 0.0).rgb;
  float l = dot(c, Y), add = 0.0;
  if (sharp > 0.0) {
    float n = at(0., -1.), s = at(0., 1.), w = at(-1., 0.), e = at(1., 0.);
    float nw = at(-1., -1.), ne = at(1., -1.), sw = at(-1., 1.), se = at(1., 1.);
    float fine = l * 0.25 + (n + s + w + e) * 0.125 + (nw + ne + sw + se) * 0.0625;
    // Soft video has its detail in coarser steps than single pixels.
    float ring = (at(-2.5, 0.) + at(2.5, 0.) + at(0., -2.5) + at(0., 2.5) + at(-1.8, -1.8) + at(1.8, -1.8) + at(-1.8, 1.8) + at(1.8, 1.8)) * 0.125;
    float d = (l - fine) * 1.6 + (fine - ring) * 1.3;
    d *= smoothstep(0.003, 0.018, abs(d)); // leaves noise and faint blocks alone
    // Little more than the brightest and darkest neighbour, against halos.
    float lo = min(l, min(min(min(n, s), min(w, e)), min(min(nw, ne), min(sw, se))));
    float hi = max(l, max(max(max(n, s), max(w, e)), max(max(nw, ne), max(sw, se))));
    float room = 0.02 + (hi - lo) * 0.35;
    add += clamp(l + d * sharp * 1.8, lo - room * sharp, hi + room * sharp) - l;
  }
  if (clear > 0.0) {
    float lod = max(0.0, log2(max(size.x, size.y) / 110.0));
    float b = wide(vec2(0), lod) * 0.25
      + (wide(vec2(1, 0), lod) + wide(vec2(-1, 0), lod) + wide(vec2(0, 1), lod) + wide(vec2(0, -1), lod)) * 0.125
      + (wide(vec2(1, 1), lod) + wide(vec2(-1, 1), lod) + wide(vec2(1, -1), lod) + wide(vec2(-1, -1), lod)) * 0.0625;
    float d = l - b;
    add += clear * 0.9 * d / (1.0 + 5.0 * abs(d)) * (1.0 - pow(abs(2.0 * l - 1.0), 3.0));
  }
  o = vec4(c + add, 1);
}`

/** Draws pictures with more sharpness and local contrast, fast enough for playing video. */
export class Enhancer {
  private gl: WebGL2RenderingContext | null
  private at: Record<string, WebGLUniformLocation | null> = {}

  constructor(private canvas: HTMLCanvasElement, redraw: () => void) {
    this.gl = canvas.getContext('webgl2', { alpha: false, antialias: false, depth: false, preserveDrawingBuffer: true })
    // Phones take the graphics context away from apps in the background.
    canvas.addEventListener('webglcontextlost', (e) => e.preventDefault())
    canvas.addEventListener('webglcontextrestored', () => { this.setup(); redraw() })
    this.setup()
  }

  get works() { return !!this.gl }

  private setup() {
    const gl = this.gl
    if (!gl) return
    const p = gl.createProgram()!
    for (const [type, src] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, fragment]] as const) {
      const s = gl.createShader(type)!
      gl.shaderSource(s, src)
      gl.compileShader(s)
      gl.attachShader(p, s)
    }
    gl.linkProgram(p)
    if (!gl.getProgramParameter(p, gl.LINK_STATUS)) {
      if (!gl.isContextLost()) this.gl = null
      return
    }
    gl.useProgram(p)
    for (const n of ['size', 'sharp', 'clear']) this.at[n] = gl.getUniformLocation(p, n)
    gl.bindTexture(gl.TEXTURE_2D, gl.createTexture())
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
  }

  draw(pic: HTMLVideoElement | ImageData, w: number, h: number, sharp: number, clear: number) {
    const gl = this.gl
    if (!gl || gl.isContextLost()) return
    if (this.canvas.width !== w || this.canvas.height !== h) { this.canvas.width = w; this.canvas.height = h }
    gl.viewport(0, 0, w, h)
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, pic)
    gl.generateMipmap(gl.TEXTURE_2D)
    gl.uniform2f(this.at.size, w, h)
    gl.uniform1f(this.at.sharp, sharp)
    gl.uniform1f(this.at.clear, clear)
    gl.drawArrays(gl.TRIANGLES, 0, 3)
  }

  free() { this.gl?.getExtension('WEBGL_lose_context')?.loseContext() }
}
