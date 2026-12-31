import { Stack } from './stack'

// The first picture is the one to improve, each further one adds to it, null ends.
let stack: Stack | undefined
onmessage = ({ data }: MessageEvent<ImageData | null>) => {
  if (!data) { postMessage(stack!.result()); return }
  if (stack) stack.add(data.data)
  else stack = new Stack(data.data, data.width, data.height)
  postMessage(null)
}
