<script>
  import { onMount } from 'svelte'
  import wing from './assets/wing.txt?raw'

  // Split the monospaced artwork along a column so the tips can flex in flight.
  const rows = wing.trimEnd().split(/\r?\n/)
  const base = rows.map(row => row.slice(0, 30)).join('\n')
  const tip = rows.map(row => row.slice(30)).join('\n')
  const body = `°               °
   ·         ·
    ·       ·
     :     :
      :   :
       : :
       @@@
      8@@@8
       @@@
       @@@
       8@8
       x@x
       o8o
        8
        o
        :`

  let path

  // Two crossings in each direction, with three climbs per circuit. The
  // different frequencies keep the return trip off the outbound path.
  function pose(t) {
    const sweep = 2 * t + .3 * Math.sin(3 * t)
    const climb = 3 * t - .5
    const x = Math.sin(sweep)
    const y = -.8 * Math.sin(climb) + .2 * Math.cos(5 * t)
    const heading = (46 - 14 * Math.cos(climb)) * Math.cos(sweep + .22)
    const size = .74 - .27 * x * x + .04 * Math.cos(t)

    // Integrate a smooth cadence instead of changing the playback rate.
    // Each six-second phrase goes from 1/3 to 2 beats/s and back, ending
    // with open wings after seven full strokes.
    const beat = 14 * t - 5 * Math.sin(2 * t)
    const effort = .75 + .25 * Math.sin(t) ** 2
    const lift = effort * Math.sin(beat)
    const fold = 9 + effort * (21 - 39 * Math.cos(beat))
    const tipLag = 18 * lift
    const pitch = 26 - 13 * Math.cos(climb) + 5 * lift
    const bank = 26 * x + 6 * Math.sin(5 * t)
    return {
      path: `translate(${22 * x}%, ${21 * y + lift}%) scale(${size})`,
      flight: `rotateZ(${heading}deg) rotateX(${pitch}deg) rotateY(${bank}deg)`,
      wing: `translateY(-50%) rotateY(${-fold}deg)`,
      tip: `rotateY(${tipLag}deg)`,
    }
  }

  onMount(() => {
    const reduced = matchMedia('(prefers-reduced-motion: reduce)')
    let animations = []
    function stop() {
      for (const animation of animations) animation.cancel()
      animations = []
    }
    function start() {
      stop()
      if (reduced.matches || !path.animate) return

      // Sample one seamless loop once. The browser interpolates transforms
      // without a JS frame loop competing with login verification.
      const frames = Array.from({ length: 361 }, (_, i) => pose(i * Math.PI / 180))
      function animate(part, elements) {
        const transform = frames.map(frame => frame[part])
        for (const element of elements) {
          animations.push(element.animate({ transform }, { duration: 12000, iterations: Infinity }))
        }
      }
      animate('path', [path])
      animate('flight', path.querySelectorAll('.flight'))
      animate('wing', path.querySelectorAll('.wing'))
      animate('tip', path.querySelectorAll('.tip'))
    }
    start()
    reduced.addEventListener('change', start)
    return () => {
      reduced.removeEventListener('change', start)
      stop()
    }
  })
</script>

<div class="path" bind:this={path}>
  <div class="butterfly">
    <div class="flight">
      {#each ['left', 'right'] as side}
        <div class="wing" class:left={side === 'left'}>
          <span>{base}</span><span class="tip">{tip}</span>
        </div>
      {/each}
      <span class="body">{body}</span>
    </div>
  </div>
</div>

<style>
  .path {
    position: absolute;
    inset: 0;
    container-type: inline-size;
    pointer-events: none;
    user-select: none;
  }
  .butterfly {
    position: absolute;
    width: 94%;
    left: 50%;
    top: 50%;
    transform: translate(-50%, -50%);
    container-type: inline-size;
    perspective: 240cqw;
    color: #899c54;
  }
  .flight {
    position: relative;
    aspect-ratio: 5 / 3;
    transform: rotateZ(-14deg) rotateX(16deg) rotateY(12deg);
    transform-style: preserve-3d;
  }
  .wing, .body {
    position: absolute;
    left: 50%;
    top: 50%;
    white-space: pre;
    font: 500 1.5cqw/.91 "Courier New", monospace;
    text-shadow: 0 0 .45em #98ae668c;
  }
  .wing {
    display: flex;
    transform-style: preserve-3d;
    transform-origin: left center;
    transform: translateY(-50%) rotateY(-14deg);
  }
  .wing span { opacity: .72; }
  .tip { transform-origin: left center; }
  .left { scale: -1 1; }
  .body {
    transform: translate(-50%, -50%);
    font-weight: bold;
    color: #77894d;
  }
  @media (max-width: 760px) {
    .path { inset: 32% -9%; }
    .butterfly { width: min(52%, clamp(108px, 19svh, 170px)); }
  }
</style>
