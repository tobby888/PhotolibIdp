import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import { passwordProgram } from '../build/passwordProgram.js'

// Exercise the generated instructions and interpreter together, including
// Vite's production constant folding, without writing to webui/dist.
export async function compile() {
  const [bundle] = await build({
    configFile: false,
    logLevel: 'error',
    plugins: [passwordProgram()],
    build: {
      lib: { entry: fileURLToPath(new URL('../src/passwordRequest.js', import.meta.url)), formats: ['es'] },
      write: false,
      rolldownOptions: { output: { codeSplitting: false } },
    },
  })
  const source = bundle.output[0].code
  assert.doesNotMatch(source, /\/api\/v1\/auth\/(?:login|password-challenge)/)
  return import('data:text/javascript;base64,' + Buffer.from(source).toString('base64'))
}
