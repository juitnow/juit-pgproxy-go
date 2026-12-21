import { $grn, banner, exec, log, plugjs, resolve, rmrf } from '@plugjs/plug'

export default plugjs({
  async build_native(): Promise<void> {
    banner('Building native code')

    await rmrf('dist/native')
    for (const os of [ 'linux', 'darwin' ]) {
      for (const nodeArch of [ 'x64', 'arm64' ]) {
        const sources = resolve('native')
        const output = resolve('dist', 'native', `${os}-${nodeArch}`, 'pgproxy-server')
        const goArch = nodeArch === 'x64' ? 'amd64' :  nodeArch
        log.notice(`Building for os=${$grn(os)} arch=${$grn(nodeArch)}`)
        await exec('go', 'build', '-trimpath', '-ldflags', '-s -w', '-o', output, {
          cwd: sources,
          env: {
            CGO_ENABLED: '0',
            GOARCH: goArch,
            GOOS: os,
          },
        })
      }
    }
  },

  async test_native(): Promise<void> {
    banner('Testing native code')
    await exec('go', 'test', '-count=1', './...', { cwd: resolve('native') })
  },

  async default(): Promise<void> {
    await this.test_native()
    await this.build_native()
  }
})
