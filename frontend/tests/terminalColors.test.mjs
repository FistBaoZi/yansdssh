import test from 'node:test'
import assert from 'node:assert/strict'
import xterm from '@xterm/xterm'
import {installTerminalColors,terminalTheme} from '../src/terminalColors.ts'

// xterm can parse the real PTY bytes without a browser. Only simulate its paint event.
function fixture(t){
  const term=new xterm.Terminal({cols:80,rows:4,scrollback:8,allowProposedApi:true})
  const decorations=[]
  let render
  const colors=installTerminalColors({
    get buffer(){return term.buffer},cols:term.cols,rows:term.rows,
    onRender(fn){render=fn;return {dispose(){render=undefined}}},
    registerMarker:offset=>term.registerMarker(offset),
    registerDecoration(spec){
      const d=term.registerDecoration(spec)
      decorations.push({d,spec})
      return d
    }
  })
  t.after(()=>{colors.dispose();term.dispose()})
  const draw=()=>render({start:0,end:term.rows-1})
  const write=async text=>{await new Promise(r=>term.write(text,r));draw()}
  const tokens=()=>decorations.filter(({d})=>!d.isDisposed).map(({spec:{marker,x,width,foregroundColor}})=>[
    term.buffer.active.getLine(marker.line).translateToString(false,x,x+width),foregroundColor
  ])
  return {write,tokens,term,draw,decorations}
}

test('提示符、命令、路径按终端列着色，重复渲染不生成额外标记',async t=>{
  const {write,term,tokens,draw,decorations}=fixture(t)
  const text='dev@server:~/项目$ cat /var/log/app.log'
  await write(text)
  const {green,blue,yellow,cyan}=terminalTheme
  assert.deepEqual(tokens(),[['dev@server',green],['~/项目',blue],['$',yellow],['cat',cyan],['/var/log/app.log',blue]])
  assert.equal(term.buffer.normal.getLine(0).translateToString(true),text)
  draw()
  assert.equal(decorations.length,5)
  await write('\r\x1b[2K[root@host ~]# ls')
  assert.deepEqual(tokens(),[['root@host',green],['~',blue],['#',yellow],['ls',cyan]])
})

test('尊重已有 ANSI 属性和全屏程序，正确处理中文和组合字符',async t=>{
  const {write,tokens}=fixture(t)
  const {green,yellow,red,blue}=terminalTheme
  await write('中文 e\u0301 失败 WARNING 成功 /目录/a \x1b[35mERROR\x1b[0m')
  const expected=[['失败',red],['WARNING',yellow],['成功',green],['/目录/a',blue]]
  assert.deepEqual(tokens(),expected)
  await write('\x1b[?1049h\x1b[HERROR /tmp')
  assert.deepEqual(tokens(),[])
  await write('\x1b[?1049l')
  assert.deepEqual(tokens(),expected)
  await write('\r\x1b[2Kerror')
  assert.deepEqual(tokens(),[['error',red]])
  await write('\r\x1b[32merror\x1b[0m')
  assert.deepEqual(tokens(),[])
})

test('只保留视口内的高亮，滚动历史记录后重新定位',async t=>{
  const {write,term,draw,tokens}=fixture(t)
  await write('error\r\n'.repeat(50))
  assert.equal(tokens().length,3)
  assert.equal(term.markers.length,3)
  term.scrollToTop()
  draw()
  assert.equal(tokens().length,4)
  assert.equal(term.markers.length,4)
  term.scrollToBottom()
  draw()
  assert.equal(tokens().length,3)
  assert.equal(term.markers.length,3)
})
