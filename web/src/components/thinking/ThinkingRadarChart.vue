<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'

const props = defineProps<{
  graph: number
  semantic: number
  topic: number
  composite: number
}>()

const canvasRef = ref<HTMLCanvasElement | null>(null)

function draw() {
  const canvas = canvasRef.value
  if (!canvas) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  const size = 220
  const dpr = window.devicePixelRatio || 1
  canvas.width = size * dpr
  canvas.height = size * dpr
  canvas.style.width = `${size}px`
  canvas.style.height = `${size}px`
  ctx.scale(dpr, dpr)
  ctx.clearRect(0, 0, size, size)

  const center = size / 2
  const radius = 78
  const axes = [
    ['graph', props.graph],
    ['semantic', props.semantic],
    ['topic', props.topic],
    ['composite', props.composite],
  ] as const

  ctx.strokeStyle = '#cbd5e1'
  ctx.fillStyle = '#64748b'
  ctx.font = '11px ui-sans-serif, system-ui'
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'

  for (let step = 1; step <= 4; step++) {
    ctx.beginPath()
    axes.forEach((_, index) => {
      const angle = -Math.PI / 2 + index * (Math.PI * 2 / axes.length)
      const r = radius * (step / 4)
      const x = center + Math.cos(angle) * r
      const y = center + Math.sin(angle) * r
      if (index === 0) ctx.moveTo(x, y)
      else ctx.lineTo(x, y)
    })
    ctx.closePath()
    ctx.stroke()
  }

  axes.forEach(([label], index) => {
    const angle = -Math.PI / 2 + index * (Math.PI * 2 / axes.length)
    ctx.beginPath()
    ctx.moveTo(center, center)
    ctx.lineTo(center + Math.cos(angle) * radius, center + Math.sin(angle) * radius)
    ctx.stroke()
    ctx.fillText(label, center + Math.cos(angle) * (radius + 22), center + Math.sin(angle) * (radius + 22))
  })

  ctx.beginPath()
  axes.forEach(([, value], index) => {
    const angle = -Math.PI / 2 + index * (Math.PI * 2 / axes.length)
    const r = radius * Math.max(0, Math.min(1, value))
    const x = center + Math.cos(angle) * r
    const y = center + Math.sin(angle) * r
    if (index === 0) ctx.moveTo(x, y)
    else ctx.lineTo(x, y)
  })
  ctx.closePath()
  ctx.fillStyle = 'rgba(87, 13, 248, 0.18)'
  ctx.strokeStyle = '#570df8'
  ctx.lineWidth = 2
  ctx.fill()
  ctx.stroke()
}

onMounted(draw)
watch(() => [props.graph, props.semantic, props.topic, props.composite], draw)
</script>

<template>
  <canvas ref="canvasRef" class="mx-auto"></canvas>
</template>