<script>
  import wing from './assets/wing.txt?raw'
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
</script>

<div class="butterfly">
  <div class="flight">
    <span class="wing left">{wing}</span>
    <span class="wing">{wing}</span>
    <span class="body">{body}</span>
  </div>
</div>

<style>
  .butterfly {
    position: absolute;
    width: 105%;
    left: 50%;
    top: 51%;
    transform: translate(-50%, -50%) rotate(-14deg);
    container-type: inline-size;
    pointer-events: none;
    user-select: none;
    color: #899c54;
  }
  .flight {
    position: relative;
    aspect-ratio: 5 / 3;
    perspective: 140cqw;
    transform: rotateX(16deg) rotateY(12deg);
    transform-style: preserve-3d;
    animation: hover 10s ease-in-out infinite;
  }
  span {
    position: absolute;
    left: 50%;
    top: 50%;
    white-space: pre;
    font: 500 1.5cqw/.91 "Courier New", monospace;
    text-shadow: 0 0 .45em #98ae668c;
  }
  .wing {
    transform-origin: left center;
    transform: translateY(-50%) rotateY(-14deg);
    opacity: .72;
    animation: flutter 5s ease-in-out infinite;
  }
  .left { scale: -1 1; }
  .body {
    transform: translate(-50%, -50%);
    font-weight: bold;
    color: #77894d;
  }
  @keyframes hover {
    50% { transform: translate(3%, -4%) rotateX(26deg) rotateY(-9deg) rotateZ(9deg); }
  }
  @keyframes flutter {
    0%, 100% { transform: translateY(-50%) rotateY(-14deg); }
    24% { transform: translateY(-50%) rotateY(-63deg); }
    41%, 69% { transform: translateY(-50%) rotateY(-5deg); }
    54% { transform: translateY(-50%) rotateY(-31deg); }
  }
  @media (max-width: 760px) {
    .butterfly { width: clamp(165px, 29svh, 258px); }
  }
  @media (prefers-reduced-motion: reduce) {
    .flight, .wing { animation: none; }
  }
</style>
