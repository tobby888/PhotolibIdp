import { svelte } from '@sveltejs/vite-plugin-svelte'
import { defineConfig } from 'vite'
import { passwordProgram } from './build/passwordProgram.js'

export default defineConfig({
  plugins: [svelte(), passwordProgram()],
  build: { outDir: '../webui/dist', emptyOutDir: true, sourcemap: false },
})
