import { randomInt } from 'node:crypto'

// The assembler and the field lists stay in the build process. Only the
// resulting local programs and their instruction numbers go to the browser.
const forms = {
  login: ['POST', '/api/v1/auth/login', ['username', 'password', 'altcha']],
  initial: ['PUT', '/api/v1/auth/initial-password', ['initialPassword', 'newPassword']],
  change: ['PUT', '/api/v1/auth/password', ['oldPassword', 'newPassword']],
  register: ['POST', '/api/v1/public/registrations',
    ['code', 'username', 'displayName', 'email', 'password', 'confirmPassword', 'emailToken']],
  reset: ['POST', '/api/v1/public/password-resets/confirm', ['token', 'newPassword', 'confirmPassword']],
}

function byteAllocator() {
  const available = Array.from({ length: 256 }, (_, i) => i)
  return () => available.splice(randomInt(available.length), 1)[0]
}

// Emit each operation only after its inputs have been produced. Independent
// steps can then move between builds without changing the wire protocol.
function schedule(pending) {
  const ready = new Set()
  const code = []
  while (pending.length) {
    const choices = pending.filter(node => node.inputs.every(r => ready.has(r)))
    if (!choices.length) throw new Error('Unresolved password program dependency')
    const node = choices[randomInt(choices.length)]
    pending.splice(pending.indexOf(node), 1)
    code.push(node.instruction, node.dst, ...node.operands)
    ready.add(node.dst)
  }
  return Buffer.from(code).toString('base64')
}

function assemble(op, [method, path, fields]) {
  const register = byteAllocator()
  const nodes = []
  function emit(instruction, ...inputs) {
    if (!Number.isInteger(instruction)) throw new Error('Unknown password instruction')
    const dst = register()
    const variable = instruction === op.JOIN || instruction === op.OBJECT
    const operands = variable ? [inputs.length, ...inputs] : inputs
    nodes.push({ instruction, dst, inputs, operands })
    return dst
  }
  function literal(value) {
    const bytes = Buffer.from(value)
    if (bytes.length > 255) throw new Error('Password program literal too long')
    const dst = register()
    nodes.push({ instruction: op.TEXT, dst, inputs: [], operands: [bytes.length, ...bytes] })
    return dst
  }

  const input = emit(op.INPUT)
  const payload = emit(op.OBJECT, ...fields.flatMap(field => {
    const name = literal(field)
    return [name, emit(op.GET, input, name)]
  }))
  const challenge = emit(op.CHALLENGE, literal('/api/v1/auth/password-challenge'))
  const id = emit(op.GET, challenge, literal('id'))
  const pub = emit(op.GET, challenge, literal('publicKey'))
  const key = emit(op.IMPORT, emit(op.DECODE, pub))
  const verb = literal(method)
  const url = literal(path)
  const context = [literal('PhotolibIdp/v1\n'), emit(op.ORIGIN), literal('\n'),
    verb, literal(' '), url, literal('\n'), id]
  const info = emit(op.JOIN, ...context)
  const padded = emit(op.PAD, emit(op.UTF8, emit(op.JSON, payload)))
  const sealed = emit(op.SEAL, key, emit(op.UTF8, info), padded)
  const enc = emit(op.GET, sealed, literal('enc'))
  const ct = emit(op.GET, sealed, literal('ct'))
  const body = emit(op.OBJECT, literal('challengeId'), id,
    literal('ciphertext'), emit(op.ENCODE, emit(op.CONCAT, enc, ct)))
  emit(op.SUBMIT, verb, url, body)
  return schedule(nodes)
}

export function passwordProgram() {
  const moduleId = 'virtual:password-program'
  return {
    name: 'password-program',
    resolveId(id) {
      if (id === moduleId) return '\0' + id
    },
    load(id) {
      if (id !== '\0' + moduleId) return
      const opcode = byteAllocator()
      const names = ['TEXT', 'INPUT', 'OBJECT', 'GET', 'CHALLENGE', 'DECODE', 'IMPORT',
        'ORIGIN', 'JOIN', 'JSON', 'UTF8', 'PAD', 'SEAL', 'CONCAT', 'ENCODE', 'SUBMIT']
      const op = Object.fromEntries(names.map(name => [name, opcode()]))
      const programs = Object.fromEntries(Object.entries(forms).map(([k, v]) => [k, assemble(op, v)]))
      return names.map(name => `export const ${name} = ${op[name]}`).join('\n') +
        `\nexport const programs = ${JSON.stringify(programs)}`
    },
  }
}
