<template>
  <div class="art" :style="{ '--paper': theme[0], '--ink': theme[1], '--color': theme[2], '--accent': theme[3] }">
    <svg viewBox="0 0 640 286" aria-hidden="true" preserveAspectRatio="xMidYMid slice">
      <g v-if="kind === 0">
        <circle cx="485" cy="90" r="46" fill="#fff2c2" />
        <path
          d="M0 143 65 133 118 145 193 129 226 145 296 88 307 92 347 49 394 90 410 83 456 139 505 108 531 122 585 82 640 117V286H0Z"
          fill="#588798"
        />
        <path
          d="M265 113 296 88 307 92 347 49 394 90 410 83 439 119 412 103 403 112 368 86 376 114 343 69 324 118 320 95 304 112 298 102Z"
          fill="#fff7e4"
        />
        <path d="M0 155 118 139 205 161 301 132 359 156 441 137 482 150 579 123 640 136V286H0Z" fill="#376473" />
        <path d="M0 152 164 183 406 166 498 181 640 143V286H0Z" fill="#22525a" />
        <path d="M0 190H640L359 286H153Z" fill="#649da0" />
        <path d="M425 190h119l-62 6 57 2-72 7 53 6h-86l47-6-64-3 57-5Z" fill="#ffdb91" />
        <path d="M0 150 117 202 213 213 99 219 388 286H0ZM640 152 539 220 603 211 422 286H640Z" fill="var(--ink)" />
        <path
          v-for="n in 18"
          :key="n"
          :transform="
            'translate(' +
            (n % 2 ? n * 6 : 640 - n * 4) +
            ' ' +
            (216 + ((n * 13) % 50)) +
            ') scale(' +
            (0.6 + (n % 5) / 8) +
            ')'
          "
          d="M-16 6 0-55 16 6Z"
          fill="#123b3e"
        />
      </g>
      <g v-else-if="kind === 1" transform="translate(490 143) rotate(-28)">
        <ellipse
          v-for="n in 20"
          :key="n"
          rx="122"
          ry="203"
          :transform="'rotate(' + n * 7 + ') scale(' + (1 - n / 33) + ')'"
          stroke="var(--color)"
          fill="none"
          stroke-width="7"
        />
        <circle r="48" fill="var(--ink)" />
      </g>
      <g v-else-if="kind === 2">
        <circle cx="541" cy="146" r="201" fill="#22201f" />
        <circle
          v-for="n in 16"
          :key="n"
          cx="541"
          cy="146"
          :r="72 + n * 8"
          stroke="#48433d"
          fill="none"
          stroke-width="2"
        />
        <circle cx="541" cy="146" r="71" fill="var(--color)" />
        <circle cx="541" cy="146" r="56" fill="none" stroke="var(--ink)" stroke-width="2" />
        <circle cx="541" cy="146" r="9" fill="var(--paper)" />
      </g>
      <g v-else-if="kind === 3">
        <circle cx="489" cy="130" r="120" fill="#fff2c9" />
        <g
          v-for="n in 11"
          :key="n"
          :transform="'translate(548 140) rotate(' + n * 137 + ') translate(' + (10 + ((n * 19) % 65)) + ' 0)'"
        >
          <path d="M0 0Q55-86 182 0Q60 85 0 0Z" :fill="['var(--color)', 'var(--ink)', 'var(--accent)'][n % 3]" />
          <path
            d="M0 0H158M40 0l30-32M78 0l38 32M94 0l24-24"
            fill="none"
            stroke="#f5e4a7"
            stroke-width="2"
            opacity=".6"
          />
        </g>
      </g>
      <g v-else-if="kind === 4">
        <circle cx="476" cy="94" r="56" fill="var(--ink)" />
        <path
          v-for="n in 10"
          :key="n"
          :transform="'translate(0 ' + n * 13 + ')'"
          d="M238 170q53-26 110 0t110 0t110 0t110 0"
          stroke="var(--color)"
          fill="none"
          stroke-width="8"
        />
      </g>
      <g v-else transform="translate(348 0)">
        <g v-for="n in 4" :key="n" :transform="'translate(0 ' + n * 47 + ')'">
          <path
            d="M0 0 130-42 254 0 130 49Z"
            :fill="n === 1 ? 'var(--accent)' : 'var(--color)'"
            stroke="var(--ink)"
            stroke-width="3"
          />
          <path d="M0 0V17L130 67V49ZM130 49V67L254 17V0Z" fill="var(--ink)" />
        </g>
      </g>
    </svg>
    <div aria-hidden="true">
      <small>{{ project.slug }}</small
      ><strong>{{ project.entry_title || project.name }}</strong
      ><i v-if="kind !== 0" />
    </div>
  </div>
</template>
<script setup>
import { computed } from 'vue'
const props = defineProps({ project: { type: Object, required: true } })
const palettes = [
  ['#acd2cd', '#123c41', '#7eb6c5', '#ebcc99'],
  ['#dfd9fc', '#302560', '#7562df', '#fff'],
  ['#ffddb1', '#2b201b', '#fc6432', '#fff'],
  ['#e0e6ce', '#204435', '#4d7244', '#919e54'],
  ['#345882', '#fff3cc', '#97c6ec', '#fff'],
  ['#e2ecfa', '#20497d', '#88b2fb', '#fff'],
  ['#192d2e', '#d7f6de', '#63ae93', '#f8dc77'],
  ['#f6dbde', '#912c51', '#c7637a', '#fff8ea'],
]
const index = computed(() => Number(props.project.id.slice(-6)) % palettes.length)
const kind = computed(() => [0, 1, 2, 3, 4, 5, 1, 5][index.value])
const theme = computed(() => palettes[index.value])
</script>
<style scoped>
.art {
  width: 100%;
  aspect-ratio: 640/286;
  position: relative;
  background: var(--paper);
  color: var(--ink);
  overflow: hidden;
  container-type: inline-size;
}
svg {
  display: block;
  width: 100%;
  height: 100%;
  position: absolute;
}
.art div {
  position: absolute;
  left: 5.5%;
  top: 10%;
  width: 46%;
}
small {
  display: block;
  font: 600 2.1cqw/1.2 ui-monospace, monospace;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
strong {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  overflow-wrap: anywhere;
  font: 700 5.2cqw/1.2 system-ui, sans-serif;
  letter-spacing: -0.04em;
  margin-top: 4cqw;
}
i {
  display: block;
  width: 11cqw;
  height: 0.45cqw;
  background: currentColor;
  opacity: 0.7;
  margin-top: 5.5cqw;
}
</style>
