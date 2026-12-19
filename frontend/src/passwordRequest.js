import { Aes256Gcm, CipherSuite, DhkemP384HkdfSha384, HkdfSha384 } from '@hpke/core'
import * as op from 'virtual:password-program'
import { api } from './api.js'

const suite = new CipherSuite({
  kem: new DhkemP384HkdfSha384(),
  kdf: new HkdfSha384(),
  aead: new Aes256Gcm(),
})
const encoder = new TextEncoder()
const decoder = new TextDecoder()
const decode = value => Uint8Array.from(atob(value), c => c.charCodeAt(0))
// WebKit sends Origin: null for same-origin mode under the page's no-referrer
// policy. Send only the site origin, never the page path or query string.
export const passwordFetchOptions = {
  redirect: 'error',
  mode: 'same-origin',
  referrerPolicy: 'strict-origin',
  cache: 'no-store',
}

// JSON allows trailing spaces. Hide small differences in password length
// without imposing a fixed limit on international names and e-mail addresses.
function pad(bytes) {
  if (bytes.length > 8192) throw new Error('提交内容过长')
  const padded = new Uint8Array(Math.ceil(bytes.length / 1024) * 1024).fill(32)
  padded.set(bytes)
  bytes.fill(0)
  return padded
}

// Local register machine. Instructions contain an opcode, destination and
// operands. Neither form fields nor challenge responses supply executable code.
export async function passwordRequest(action, input) {
  if (location.protocol !== 'https:' || !globalThis.isSecureContext || !globalThis.crypto?.subtle) {
    throw new Error('请通过 HTTPS 使用支持 Web Crypto 的浏览器，密码未发送')
  }
  if (!Object.hasOwn(op.programs, action)) throw new Error('无效的密码操作')
  const code = decode(op.programs[action])
  const regs = []
  let pc = 0
  const read = () => regs[code[pc++]]
  while (pc < code.length) {
    const instruction = code[pc++]
    const dst = code[pc++]
    switch (instruction) {
      case op.TEXT: {
        const size = code[pc++]
        regs[dst] = decoder.decode(code.subarray(pc, pc + size))
        pc += size
        break
      }
      case op.INPUT: regs[dst] = input; break
      case op.OBJECT: {
        const count = code[pc++]
        const obj = Object.create(null)
        for (let i = 0; i < count; i += 2) obj[read()] = read()
        regs[dst] = obj
        break
      }
      case op.GET: regs[dst] = read()[read()]; break
      case op.CHALLENGE: {
        const challenge = await api(read(), { ...passwordFetchOptions, method: 'POST' })
        if (!/^[\w-]{43}$/.test(challenge?.id) || typeof challenge?.publicKey !== 'string') {
          throw new Error('无法获取加密参数，请刷新页面后重试')
        }
        regs[dst] = challenge
        break
      }
      case op.DECODE: regs[dst] = decode(read()); break
      case op.IMPORT: regs[dst] = await suite.kem.deserializePublicKey(read()); break
      case op.ORIGIN: regs[dst] = location.origin; break
      case op.JOIN: regs[dst] = Array.from({ length: code[pc++] }, read).join(''); break
      case op.JSON: regs[dst] = JSON.stringify(read()); break
      case op.UTF8: regs[dst] = encoder.encode(read()); break
      case op.PAD: regs[dst] = pad(read()); break
      case op.SEAL: {
        const recipientPublicKey = read()
        const info = read()
        const plaintext = read()
        try {
          regs[dst] = await suite.seal({ recipientPublicKey, info }, plaintext)
        } finally {
          plaintext.fill(0)
        }
        break
      }
      case op.CONCAT: {
        const a = new Uint8Array(read())
        const b = new Uint8Array(read())
        const result = new Uint8Array(a.length + b.length)
        result.set(a)
        result.set(b, a.length)
        regs[dst] = result
        break
      }
      case op.ENCODE: regs[dst] = btoa(String.fromCharCode(...read())); break
      case op.SUBMIT: {
        const method = read()
        const path = read()
        const body = read()
        return api(path, { ...passwordFetchOptions, method, body })
      }
      default: throw new Error('密码组件加载失败，请刷新页面后重试')
    }
  }
  throw new Error('密码组件加载失败，请刷新页面后重试')
}
