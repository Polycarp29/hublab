<template>
  <svg class="wall" aria-hidden="true" viewBox="0 0 1360 800" preserveAspectRatio="xMidYMid slice">
    <rect width="1360" height="800" style="fill: var(--w1)" />
    <path d="M0 640C260 520 420 760 700 600S1080 260 1360 330V800H0Z" style="fill: var(--w2)" />
    <path d="M0 740C300 640 520 800 820 660S1180 420 1360 470V800H0Z" style="fill: var(--w3)" />
    <path d="M180 800C460 720 640 800 900 720S1200 590 1360 610V800Z" style="fill: var(--w2)" />
  </svg>
</template>

<style scoped>
.wall { --w1: #071A33; --w2: #0C3A73; --w3: #1B6FC9; position: fixed; inset: 0; width: 100%; height: 100%; z-index: -1; pointer-events: none; }
.th-light .wall { --w1: #CFE3F7; --w2: #8DBDEB; --w3: #3F8BD6; }
</style>
