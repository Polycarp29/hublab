<template>
  <svg class="wall" aria-hidden="true" viewBox="0 0 1360 800" preserveAspectRatio="xMidYMid slice">
    <path d="M1360 0 V520 L820 0 Z" style="fill: var(--wall1)" />
    <path d="M1360 120 V800 H1180 L980 300 Z" style="fill: var(--wall2)" />
    <path d="M0 800 V420 L460 800 Z" style="fill: var(--wall1)" />
    <path d="M1360 430 V800 H1250 Z" style="fill: var(--wall3)" />
  </svg>
</template>

<style scoped>
.wall { position: fixed; inset: 0; width: 100%; height: 100%; z-index: -1; pointer-events: none; }
</style>
