import { spawn } from 'node:child_process'
import { tmpdir } from 'node:os'
import { join, sep } from 'node:path'

/**
 * Playwright 先跑 globalTeardown 再停 webServer：后端退出前 SQLite/包目录被占用。
 * 因此 spawn 独立 Node 清理进程（detached + unref，不阻塞 Playwright 退出），
 * 后端停止后重试删除临时目录。仅允许系统临时区 skillhub-e2e-data- 前缀目录。
 */
export default async function globalTeardown(): Promise<void> {
  const dir = process.env.E2E_DATA_DIR
  if (!dir) return
  const resolved = join(dir)
  const base = tmpdir()
  if (!resolved.startsWith(base + sep) || resolved.split(sep).pop()?.startsWith('skillhub-e2e-data-') !== true) {
    return
  }
  const script = [
    'const fs=require("fs"),p=process.argv[1];',
    'const deadline=Date.now()+90000;',
    '(function loop(){',
    'try{fs.rmSync(p,{recursive:true,force:true});}catch{}',
    'if(fs.existsSync(p)&&Date.now()<deadline)setTimeout(loop,1000);',
    '})();'
  ].join('')
  const child = spawn(process.execPath, ['-e', script, resolved], {
    detached: true,
    stdio: 'ignore',
    windowsHide: true
  })
  child.unref()
}
