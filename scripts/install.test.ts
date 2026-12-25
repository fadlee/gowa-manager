import { afterEach, describe, expect, test } from 'bun:test'
import { createHash } from 'node:crypto'
import { chmod, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { TARGETS } from './release/build-go'

const script = resolve('install.sh')
const asset = 'gowa-manager-linux-amd64'
const binary = '#!/bin/sh\necho "GOWA Manager vtest"\n'
const sha256 = (text: string) => createHash('sha256').update(text).digest('hex')

const dirs: string[] = []
afterEach(async () => {
  await Promise.all(dirs.splice(0).map(dir => rm(dir, { recursive: true, force: true })))
})

// Runs install.sh with a fake uname and a fake curl that serves `release`.
async function install(release: Record<string, string>, machine = 'x86_64') {
  const dir = await mkdtemp(join(tmpdir(), 'gowa-install-'))
  dirs.push(dir)
  await mkdir(join(dir, 'bin'))
  await mkdir(join(dir, 'release'))
  for (const [name, content] of Object.entries(release)) await writeFile(join(dir, 'release', name), content)
  const tools = {
    uname: `#!/bin/sh\n[ "$1" = -m ] && echo ${machine} || echo Linux\n`,
    // curl -fsSL -o <dest> <url>
    curl: `#!/bin/sh\ncp "${dir}/release/$(basename "$4")" "$3" 2>/dev/null || exit 22\n`,
  }
  for (const [name, content] of Object.entries(tools)) {
    await writeFile(join(dir, 'bin', name), content)
    await chmod(join(dir, 'bin', name), 0o755)
  }
  const installDir = join(dir, 'out')
  const proc = Bun.spawnSync(['bash', script], {
    env: { ...process.env, PATH: `${join(dir, 'bin')}:${process.env.PATH}`, INSTALL_DIR: installDir },
  })
  const installed = await readFile(join(installDir, 'gowa-manager'), 'utf8').catch(() => null)
  return { code: proc.exitCode, output: proc.stdout.toString() + proc.stderr.toString(), installed }
}

describe.skipIf(process.platform === 'win32')('install.sh', () => {
  test('installs the asset name the release publishes, after checking it', async () => {
    const result = await install({ [asset]: binary, 'checksums-go.txt': `${sha256('x')}  other\n${sha256(binary)}  ${asset}\n` })
    expect(result.output).toContain('GOWA Manager vtest')
    expect(result.code).toBe(0)
    expect(result.installed).toBe(binary)
  })

  test('uses the names built by the release script', () => {
    const outfile = (goos: string, goarch: string) => TARGETS.find(t => t.goos === goos && t.goarch === goarch)?.outfile
    expect(outfile('linux', 'amd64')).toBe(asset)
    expect(outfile('linux', 'arm64')).toBe('gowa-manager-linux-arm64')
    expect(outfile('darwin', 'amd64')).toBe('gowa-manager-macos-amd64')
    expect(outfile('darwin', 'arm64')).toBe('gowa-manager-macos-arm64')
  })

  test.each([
    ['the checksum differs', { [asset]: binary, 'checksums-go.txt': `${sha256('other')}  ${asset}\n` }],
    ['the asset has no checksum', { [asset]: binary, 'checksums-go.txt': `${sha256(binary)}  other\n` }],
    ['the asset is missing', { 'checksums-go.txt': `${sha256(binary)}  ${asset}\n` }],
    ['the binary does not run', { [asset]: '#!/bin/sh\nexit 1\n', 'checksums-go.txt': `${sha256('#!/bin/sh\nexit 1\n')}  ${asset}\n` }],
  ])('installs nothing when %s', async (_reason, release) => {
    const result = await install(release as Record<string, string>)
    expect(result.code).not.toBe(0)
    expect(result.installed).toBeNull()
  })

  test('rejects an unsupported architecture', async () => {
    expect((await install({}, 'riscv64')).code).not.toBe(0)
  })
})
