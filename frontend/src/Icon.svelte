<script module>
  const paths = {
    users: 'M15 20v-1.5A4.5 4.5 0 0 0 10.5 14h-4A4.5 4.5 0 0 0 2 18.5V20M12 7.5a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0M16 4.2a3.5 3.5 0 0 1 0 6.6M17.5 14.1a5 5 0 0 1 4.5 5V20',
    'student-ids': 'M4 7h16q2 0 2 2v10q0 2-2 2H4q-2 0-2-2V9q0-2 2-2ZM9 3h6M11 12.5a2 2 0 1 1-4 0 2 2 0 1 1 4 0M5.5 18q3.5-5 7 0M15 12h3.5M15 16h2',
    apps: 'M5 3h4q1 0 1 1v5q0 1-1 1H4q-1 0-1-1V5q0-2 2-2ZM15 3h4q2 0 2 2v4q0 1-1 1h-5q-1 0-1-1V4q0-1 1-1ZM4 14h5q1 0 1 1v5q0 1-1 1H5q-2 0-2-2v-4q0-1 1-1ZM15 14h5q1 0 1 1v4q0 2-2 2h-4q-1 0-1-1v-5q0-1 1-1Z',
    codes: 'M2 10V6q0-1 1-1h18q1 0 1 1v4a2 2 0 1 0 0 4v4q0 1-1 1H3q-1 0-1-1v-4a2 2 0 0 0 0-4ZM15 5v2m0 4v2m0 4v2',
    reviews: 'M8 5H6q-2 0-2 2v13q0 2 2 2h12q2 0 2-2V7q0-2-2-2h-2M9 2h6q1 0 1 1v3H8V3q0-1 1-1ZM8.5 14l2.5 2.5 5-5',
    'login-logs': 'M3 4v5h5M3.5 9a9 9 0 1 1 .3 7M12 7v5l3.5 2',
    settings: 'm10 2-.6 2.2-2.3 1.4-2.2-.5-2.1 3.6 1.6 1.7v3.2l-1.6 1.7 2.1 3.6 2.2-.5 2.3 1.4.6 2.2h4l.6-2.2 2.3-1.4 2.2.5 2.1-3.6-1.6-1.7v-3.2l1.6-1.7-2.1-3.6-2.2.5-2.3-1.4L14 2ZM15.5 12a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0',
    sidebar: 'M5 4h14q2 0 2 2v12q0 2-2 2H5q-2 0-2-2V6q0-2 2-2ZM9 4v16',
    menu: 'M3 6h18M3 12h18M3 18h18',
    logout: 'M10 4H5q-2 0-2 2v12q0 2 2 2h5M10 12h11m-5-5 5 5-5 5',
    plus: 'M5 12h14M12 5v14',
    search: 'M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0Zm-2 5 6 6',
    check: 'M4 12l5 5L20 6',
    close: 'M6 6l12 12M18 6 6 18',
    'chevron-down': 'm6 9 6 6 6-6',
    'chevron-left': 'm15 6-6 6 6 6',
    'chevron-right': 'm9 6 6 6-6 6',
    more: 'M5 12h.1M12 12h.1M19 12h.1',
    edit: 'm4 16-1 5 5-1L21 7l-4-4ZM14 6l4 4',
    trash: 'M3 6h18M9 6V3h6v3M5.5 6l1 15h11l1-15M10 10v7M14 10v7',
    key: 'M21 9a6 6 0 1 0-11.6 2.2L3 17.6V21h4v-3h3v-2l2-1.8A6 6 0 0 0 21 9ZM16 8l.2-.2',
    copy: 'M10 8h9q2 0 2 2v9q0 2-2 2h-9q-2 0-2-2v-9q0-2 2-2ZM15 5V4a1 1 0 0 0-1-1H5Q3 3 3 5v9a1 1 0 0 0 1 1h1',
    ban: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM6 6l12 12',
    external: 'M10 5H5q-2 0-2 2v12q0 2 2 2h12q2 0 2-2v-5M14 3h7v7M10 14 21 3',
    upload: 'M12 16V3m-6 6 6-6 6 6M3 16v3q0 2 2 2h14q2 0 2-2v-3',
    download: 'M12 3v13m-6-6 6 6 6-6M3 16v3q0 2 2 2h14q2 0 2-2v-3',
  }
</script>

<script>
  let { name, size = 18 } = $props()
</script>

<svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor"
     stroke-width={name === 'more' ? 3.5 : 1.7} stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
  <path d={paths[name]} />
</svg>
