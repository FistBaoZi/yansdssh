import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Terminal } from '@xterm/xterm'
import { SearchAddon } from '@xterm/addon-search'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { ArrowDown, ArrowUp, ClipboardPaste, Copy, FolderOpen, LoaderCircle, Power, RotateCw, Search, ShieldCheck, Terminal as TermIcon, X } from 'lucide-react'
import { api, rt, address, errorText, on, type Ask, type Profile, type Notify, type Tab, type ConnectionAuth } from './api'
import { CommandButton } from './QuickTools'
import { MonitorButton, MonitorSummary, useServerMonitor } from './Monitor'
import { installTerminalColors, terminalTheme } from './terminalColors'
import { nextDelay, retrySeconds, type TerminalChange } from './Reconnect'

Terminal.strings.promptLabel='远程终端输入'
Terminal.strings.tooMuchOutput='输出过多，请滚动查看'

type Props={
  tab:Tab; visible:boolean; focused:boolean; split:boolean; position:number; focus:()=>void; autoRetry:boolean
  update:(id:string,state:Tab['state'],change?:TerminalChange)=>void
  secrets:Map<string,ConnectionAuth>; size:number; close:()=>void; reconnect:()=>void; ask:Ask; notify:Notify
  filesOpen:boolean; showFiles:()=>void
}
export function Workspace({tab,visible,focused,split,position,focus,autoRetry,update,secrets,ask,notify,size,close,reconnect,filesOpen,showFiles}:Props){
  const {id,profile,state}=tab
  const wire=tab.wire??id
  const wantsRetry=useRef(autoRetry)
  const [retry,setRetry]=useState('')
  const stopRetry=useRef<()=>void>(()=>{})
  const isFocused=useRef(focused)
  isFocused.current=focused
  wantsRetry.current=autoRetry
  useEffect(()=>{if(!autoRetry)stopRetry.current()},[autoRetry])
  const pane=useRef<HTMLDivElement>(null)
  const term=useRef<Terminal>(null)
  const finder=useRef<SearchAddon>(null)
  const fit=useRef<FitAddon>(null)
  const [find,setFind]=useState(false)
  const [text,setText]=useState('')
  const [match,setMatch]=useState(true)
  const search=useRef<HTMLInputElement>(null)
  const [grid,setGrid]=useState('')
  const connected=state==='connected'
  const monitor=useServerMonitor(wire,connected&&visible)
  function toggleSearch(open:boolean){
    setFind(open)
    if(open)requestAnimationFrame(()=>{search.current?.focus();search.current?.select()})
    else {term.current?.clearSelection();term.current?.focus()}
  }
  function searchFor(value:string,back=false){
    setText(value)
    const f=finder.current
    if(!value)term.current?.clearSelection()
    setMatch(!value||!!(back?f?.findPrevious(value):f?.findNext(value)))
  }
  const copy=useCallback(async()=>{
    const selection=term.current?.getSelection()
    if(!selection)return notify('请先在终端中选中文字')
    try{await rt!.ClipboardSetText(selection);term.current?.clearSelection();notify('已复制到剪贴板')}
    catch{notify('无法写入剪贴板',true)}
    term.current?.focus()
  },[notify])
  const generation=useRef(0)
  const paste=useCallback(async(input?:string)=>{
    const before=generation.current
    const t=term.current
    if(!t||t.options.disableStdin)return
    try{
      const content=input??await rt!.ClipboardGetText()
      if(!content)return
      if(/[\r\n\x1b]/.test(content)&&!await ask({kind:'paste',title:'粘贴多行内容？',detail:'内容含有换行或控制字符，粘贴后可能立即执行命令。',code:content.slice(0,800)+(content.length>800?'…':''),action:'确认粘贴'}))return
      if(generation.current===before&&term.current===t&&!t.options.disableStdin){t.paste(content);t.focus()}
    }catch{notify('无法读取剪贴板',true)}
  },[ask,notify])

  useLayoutEffect(()=>{
    const el=pane.current!
    const t=new Terminal({
      allowProposedApi:true,allowTransparency:false,
      cursorBlink:true,cursorStyle:'block',fontSize:size,scrollback:10000,lineHeight:1.18,
      fontFamily:'"Cascadia Mono", Consolas, "Microsoft YaHei UI", monospace',
      theme:terminalTheme,
      linkHandler:{activate:()=>{}},disableStdin:true,
    })
    const fitter=new FitAddon(), f=new SearchAddon()
    t.loadAddon(fitter);t.loadAddon(f)
    t.open(el)
    const colors=installTerminalColors(t)
    term.current=t;fit.current=fitter;finder.current=f
    t.parser.registerOscHandler(52,()=>true)
    let disposed=false,online=false,stopped=false,attempt=0,current=id,savedID=''
    let input=Promise.resolve(),resize=Promise.resolve()
    let unbind=()=>{}
    let timer=0,stable=0
    t.onData(data=>{
      if(!online||disposed||!isFocused.current)return
      const source=current
      input=input.then(async()=>{
        if(!disposed&&online&&source===current)await api.Input(source,data)
      }).catch(e=>{if(online&&source===current&&!disposed)notify(errorText(e),true)})
    })
    t.attachCustomKeyEventHandler(e=>{
      const key=e.key.toLowerCase()
      if(e.ctrlKey&&e.shiftKey&&['d','l'].includes(key))return false
      if(e.ctrlKey&&e.shiftKey&&['c','v','f'].includes(key)){
        if(e.type==='keydown'){
          e.preventDefault()
          if(key==='c')copy()
          if(key==='v')paste()
          if(key==='f')toggleSearch(true)
        }
        return false
      }
      return !(e.ctrlKey&&key==='tab')
    })
    function handlePaste(e:ClipboardEvent){
      e.preventDefault();e.stopImmediatePropagation()
      paste(e.clipboardData?.getData('text/plain'))
    }
    el.addEventListener('paste',handlePaste,true)
    function syncSize(){
      setGrid(t.cols+' × '+t.rows)
      if(!online)return
      const {cols,rows}=t,source=current
      resize=resize.then(async()=>{
        if(!disposed&&online&&source===current)await api.Resize(source,cols,rows)
      }).catch(()=>{})
    }
    t.onResize(syncSize)
    const measure=()=>{if(el.clientWidth&&el.clientHeight)fitter.fit()}
    const observer=new ResizeObserver(measure)
    observer.observe(el)
    measure()
    function finish(message:string,retryable=false){
      if(disposed||stopped)return
      online=false;generation.current++
      t.options.disableStdin=true
      window.clearTimeout(stable)
      unbind()
      const delay=nextDelay(wantsRetry.current,retryable,savedID,attempt)
      if(!delay){
        stopped=true
        setRetry('')
        update(id,'closed',{error:message+(retryable&&attempt>=retrySeconds.length?'，已停止自动重连':'')})
        return
      }
      attempt++
      update(id,'retrying',{wire:current})
      const deadline=Date.now()+delay*1000
      function tick(){
        if(disposed||stopped)return
        const left=Math.ceil((deadline-Date.now())/1000)
        if(left>0){
          setRetry('连接中断，'+left+' 秒后重连（'+attempt+'/'+retrySeconds.length+'）')
          timer=window.setTimeout(tick,1000)
          return
        }
        if(!wantsRetry.current){stopRetry.current();return}
        current=crypto.randomUUID()
        update(id,'retrying',{wire:current})
        setRetry('正在重新连接（'+attempt+'/'+retrySeconds.length+'）')
        void start(current,{...profile,id:savedID},{secret:'',remember:false,useSaved:true})
      }
      tick()
    }
    stopRetry.current=()=>{
      if(disposed||stopped||online||attempt===0)return
      stopped=true
      window.clearTimeout(timer)
      unbind()
      void api.Disconnect(current)
      update(id,'closed',{error:'已停止自动重连'})
    }
    async function start(source:string,p:Profile,auth:ConnectionAuth){
      let ack=0,ended=false
      const output=on<string>('terminal:'+source,b64=>{
        if(ended||disposed||source!==current)return
        const raw=atob(b64)
        const buf=new Uint8Array(raw.length)
        for(let i=0;i<raw.length;i++)buf[i]=raw.charCodeAt(i)
        t.write(buf,()=>{if(++ack>=8){api.Ack(source,ack);ack=0}})
      })
      const exit=on<string>('closed:'+source,(msg,retryable)=>{
        if(ended||disposed||source!==current)return
        ended=true
        finish(msg,retryable)
      })
      unbind=()=>{ended=true;output();exit()}
      if(source!==id){
        t.reset()
        t.writeln('\x1b[36m正在建立新的 SSH 会话，原命令不会重发。\x1b[0m')
      }
      try{
        const result=await api.ConnectTerminal(source,p,auth,t.cols,t.rows)
        if(disposed||stopped||source!==current){void api.Disconnect(source);return}
        if(ended)return
        if(result.message){finish(result.message,result.retryable);return}
        savedID=result.profileId||''
        online=true;t.options.disableStdin=false
        input=Promise.resolve();resize=Promise.resolve()
        const next={...p,id:savedID||p.id,saved:!!savedID}
        update(id,'connected',{profile:next,wire:source});syncSize()
        if(attempt){
          setRetry('')
          notify('已重新连接 '+address(p))
          stable=window.setTimeout(()=>{attempt=0},30000)
        }
        if(isFocused.current&&el.clientWidth&&!document.querySelector('dialog[open]')&&!document.activeElement?.closest('.sidebar'))t.focus()
      }catch(e){if(!ended&&!disposed)finish(errorText(e))}
    }
    const initial=secrets.get(id)
    secrets.delete(id)
    if(initial)void start(id,profile,initial)
    else finish('未取得本次连接的认证信息')
    return ()=>{
      disposed=true
      window.clearTimeout(timer);window.clearTimeout(stable)
      observer.disconnect();el.removeEventListener('paste',handlePaste,true)
      unbind();colors.dispose();t.dispose();term.current=null
      void api.Disconnect(current)
    }
  },[id])
  useEffect(()=>{
    if(!term.current)return
    term.current.options.fontSize=size
    if(visible){
      fit.current?.fit()
      if(focused&&connected&&!find&&!document.querySelector('dialog[open]')&&!document.activeElement?.closest('.files'))term.current.focus()
    }
  },[size,visible,focused,connected])

  return <section className={'workspace'+(focused?' active-pane':'')} hidden={!visible}
    data-pane={split?position:undefined} style={split?{order:position}:undefined} onPointerDownCapture={()=>{if(!focused)focus()}} onFocusCapture={()=>{if(!focused)focus()}}>
    <div className="terminal-side">
      <div className="terminal-head">
        <TermIcon/><span title={address(profile)}>{address(profile)}</span>
        <CommandButton send={text=>void paste(text)} notify={notify} disabled={!connected}/>
        {connected&&<MonitorButton monitor={monitor}/>}
        <button className="icon" title="查找 (Ctrl+Shift+F)" onClick={()=>toggleSearch(!find)}><Search/></button>
        <button className="icon optional-action" title="复制 (Ctrl+Shift+C)" onClick={copy}><Copy/></button>
        <button className="icon optional-action" title="粘贴 (Ctrl+Shift+V)" disabled={!connected} onClick={()=>paste()}><ClipboardPaste/></button>
        <button className="icon" title="显示远程文件 (Ctrl+Shift+L)" aria-controls="files-panel" aria-pressed={filesOpen} onClick={showFiles}><FolderOpen/></button>
        <button className="icon power" title={connected?'断开连接':'关闭标签页'} onClick={close}><Power/></button>
      </div>
      {find&&<div className="find">
        <input ref={search} aria-label="查找终端内容" placeholder="查找终端内容" value={text} onChange={e=>searchFor(e.target.value)} onKeyDown={e=>{
          if(e.key==='Enter')searchFor(text,e.shiftKey)
          if(e.key==='Escape')toggleSearch(false)
        }}/>{!match&&<small>无匹配</small>}
        <button title="上一个" className="icon" onClick={()=>searchFor(text,true)}><ArrowUp/></button>
        <button title="下一个" className="icon" onClick={()=>searchFor(text)}><ArrowDown/></button>
        <button title="关闭查找" className="icon" onClick={()=>toggleSearch(false)}><X/></button>
      </div>}
      <div ref={pane} className="terminal" onContextMenu={e=>{e.preventDefault();if(term.current?.hasSelection())copy();else paste()}}/>
      {state==='connecting'&&<div className="waiting"><LoaderCircle className="spin"/>正在连接 {profile.host}…<button className="secondary" onClick={close}>取消连接</button></div>}
      {state==='retrying'&&<div className="ended retrying"><LoaderCircle className="spin"/><span>{retry}</span><button className="secondary" onClick={()=>stopRetry.current()}>停止重连</button></div>}
      {state==='closed'&&<div className="ended"><span>{tab.error}</span><button className="primary" onClick={reconnect}><RotateCw/>重新连接</button></div>}
      <div className="status">
        <div className="connection-status">{connected?<><ShieldCheck/>已连接</>:state==='connecting'?'连接中':state==='retrying'?'重连中':'未连接'}</div>
        {connected&&<MonitorSummary monitor={monitor}/>}
        <span className="terminal-grid">{grid}</span><span className="terminal-encoding">UTF-8</span>
      </div>
    </div>
  </section>
}
