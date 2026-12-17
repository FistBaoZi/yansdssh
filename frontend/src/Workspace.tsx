import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Terminal } from '@xterm/xterm'
import { SearchAddon } from '@xterm/addon-search'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { ArrowDown, ArrowUp, ArrowLeft, ArrowRight, ArrowDownWideNarrow, ChevronDown, FolderSearch, FilePenLine, FolderUp, ArrowUpToLine, ChevronRight, ClipboardPaste, Copy, Download, File, Folder, FolderOpen, FolderPlus, House, Link2, LoaderCircle, PanelRight, Power, RefreshCw, RotateCw, Search, ShieldCheck, Terminal as TermIcon, X } from 'lucide-react'
import { api, rt, address, bytes, errorText, inProgress, on, readableTime, type Ask, type Job, type Profile, type Listing, type RemoteEntry, type SearchResult, type Notify, type Tab, type ConnectionAuth } from './api'
import { RemoteEditor } from './RemoteEditor'
import { NewFolder } from './Dialogs'
import { CommandButton, BookmarkButton } from './QuickTools'
import { MonitorButton } from './Monitor'
import { nextDelay, retrySeconds, type TerminalChange } from './Reconnect'
import { fileRows, fullPath, navigate, type Order, type History } from './fileList'

Terminal.strings.promptLabel='远程终端输入'
Terminal.strings.tooMuchOutput='输出过多，请滚动查看'

type Props={
  tab:Tab; visible:boolean; focused:boolean; split:boolean; position:number; focus:()=>void; autoRetry:boolean
  update:(id:string,state:Tab['state'],change?:TerminalChange)=>void
  secrets:Map<string,ConnectionAuth>; size:number; close:()=>void; reconnect:()=>void; ask:Ask; notify:Notify
  showJobs:()=>void; jobs:Job[]
}
export function Workspace({tab,visible,focused,split,position,focus,autoRetry,update,secrets,ask,notify,size,close,reconnect,showJobs,jobs}:Props){
  const {id,profile,state}=tab
  const wire=tab.wire??id
  const wantsRetry=useRef(autoRetry)
  const [retry,setRetry]=useState('')
  const stopRetry=useRef<()=>void>(()=>{})
  const isFocused=useRef(focused)
  isFocused.current=focused
  wantsRetry.current=autoRetry
  const [right,setRight]=useState(!split)
  const splitMode=useRef(split)
  useLayoutEffect(()=>{
    if(splitMode.current!==split){
      setRight(!split)
      splitMode.current=split
    }
  },[split])
  useEffect(()=>{if(!autoRetry)stopRetry.current()},[autoRetry])
  useEffect(()=>{if(split&&!focused)setRight(false)},[split,focused])
  const pane=useRef<HTMLDivElement>(null)
  const term=useRef<Terminal>(null)
  const finder=useRef<SearchAddon>(null)
  const fit=useRef<FitAddon>(null)
  const fileSearch=useRef<HTMLInputElement>(null)
  const [find,setFind]=useState(false)
  const [text,setText]=useState('')
  const [match,setMatch]=useState(true)
  const search=useRef<HTMLInputElement>(null)
  const [grid,setGrid]=useState('')
  const connected=state==='connected'
  useEffect(()=>{
    if(!focused||!connected)return
    function focusSearch(e:KeyboardEvent){
      if(!e.ctrlKey||!e.shiftKey||e.altKey||e.key.toLowerCase()!=='l'||document.querySelector('dialog[open]'))return
      e.preventDefault();e.stopPropagation()
      setRight(true)
      requestAnimationFrame(()=>{fileSearch.current?.focus();fileSearch.current?.select()})
    }
    window.addEventListener('keydown',focusSearch,true)
    return ()=>window.removeEventListener('keydown',focusSearch,true)
  },[focused,connected])
  const pending=jobs.filter(inProgress)
  const [draft,setDraft]=useState<{dir:string;name:string}>()
  const [reload,setReload]=useState(0)
  const changes=jobs.filter(j=>j.upload&&!inProgress(j)).length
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
      allowProposedApi:false,allowTransparency:false,
      cursorBlink:true,cursorStyle:'block',fontSize:size,scrollback:10000,lineHeight:1.18,
      fontFamily:'"Cascadia Mono", Consolas, "Microsoft YaHei UI", monospace',
      theme:{background:'#0e1218',foreground:'#dde4eb',cursor:'#61e2c5',cursorAccent:'#10151b',selectionBackground:'#245b60',
        black:'#253343',brightBlack:'#708297',red:'#ff797c',green:'#76d9ae',yellow:'#f5ce8d',blue:'#7badfa',magenta:'#d9a2f7',cyan:'#64dfdc',white:'#e2e9ef'},
      linkHandler:{activate:()=>{}},disableStdin:true,
    })
    const fitter=new FitAddon(), f=new SearchAddon()
    t.loadAddon(fitter);t.loadAddon(f)
    t.open(el)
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
      unbind();t.dispose();term.current=null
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
  },[size,visible,focused,connected,right])

  return <section className={'workspace'+(focused?' active-pane':'')} hidden={!visible}
    data-pane={split?position:undefined} style={split?{order:position}:undefined} onPointerDownCapture={()=>{if(!focused)focus()}} onFocusCapture={()=>{if(!focused)focus()}}>
    <div className="terminal-side">
      <div className="terminal-head">
        <TermIcon/><span title={address(profile)}>{address(profile)}</span>
        <CommandButton send={text=>void paste(text)} notify={notify} disabled={!connected}/>
        {connected&&<MonitorButton id={wire} visible={visible}/>}
        <button className="icon" title="查找 (Ctrl+Shift+F)" onClick={()=>toggleSearch(!find)}><Search/></button>
        <button className="icon optional-action" title="复制 (Ctrl+Shift+C)" onClick={copy}><Copy/></button>
        <button className="icon optional-action" title="粘贴 (Ctrl+Shift+V)" disabled={!connected} onClick={()=>paste()}><ClipboardPaste/></button>
        <button className="icon" title={right?'收起远程文件':'显示远程文件'} aria-pressed={right} onClick={()=>setRight(!right)}><PanelRight/></button>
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
      <div className="status">{connected?<><ShieldCheck/>已连接</>:state==='connecting'?'连接中':state==='retrying'?'重连中':'未连接'}<span>{grid}</span>UTF-8</div>
    </div>
    {connected&&<FilePane profile={profile} fileSearch={fileSearch} id={wire} open={right&&(!split||focused)} visible={visible&&focused} refresh={changes+':'+reload} edit={setDraft}
      notify={notify} pending={pending} showJobs={showJobs}/>}
    {draft&&<RemoteEditor id={wire} dir={draft.dir} name={draft.name} online={connected} ask={ask}
      close={()=>setDraft(undefined)} saved={()=>setReload(n=>n+1)} download={()=>api.Download(wire,draft.dir,draft.name)
        .then(()=>setDraft(undefined)).catch(e=>notify(errorText(e),true))}/>}
  </section>
}

type Entry = RemoteEntry
type Drag = {x:number;y:number;pointer:number;item:Entry;started:boolean}

function FilePane({id,profile,open,visible,refresh,notify,pending,showJobs,edit,fileSearch}:{
  profile:Profile
  fileSearch:React.RefObject<HTMLInputElement|null>
  id:string;open:boolean;visible:boolean;refresh:string;notify:Notify;pending:Job[];showJobs:()=>void
  edit:(file:{dir:string;name:string})=>void
}){
  const [listing,setListing]=useState<Listing>({path:'',entries:[]})
  const [dir,setDir]=useState('')
  const [history,setHistory]=useState<History>({back:[],forward:[]})
  const [filter,setFilter]=useState('')
  const [order,setOrder]=useState<Order>('name')
  const [results,setResults]=useState<SearchResult>()
  const [searching,setSearching]=useState(false)
  const [searchError,setSearchError]=useState('')
  const request=useRef('')
  const locate=useRef('')
  const entries=useMemo(()=>fileRows(listing,filter,order,results?.entries),[listing,filter,order,results])
  const [loading,setLoading]=useState(false)
  const [error,setError]=useState('')
  const [selected,select]=useState('')
  const [folder,setFolder]=useState(false)
  const [menu,setMenu]=useState(false)
  const [moving,setMoving]=useState(false)
  const [over,setOver]=useState(false)
  const start=useRef<Drag|null>(null)
  const nativeDrag=useRef(false)
  const serial=useRef(0)
  const panel=useRef<HTMLDivElement>(null)
  const area=useRef<HTMLDivElement>(null)
  const localZone=useRef<HTMLButtonElement>(null)
  const current=listing.path
  const chosen=entries.find(e=>fullPath(e)===selected)
  const busy=loading||!current||searching
  const canUpload=!busy&&!results
  const job=pending[0]
  const fail=(e:unknown)=>notify(errorText(e),true)

  function stopSearch(){
    if(request.current){
      const rid=request.current
      request.current=''
      void api.CancelFileSearch(id,rid).catch(()=>{})
    }
    setSearching(false);setSearchError('');setResults(undefined)
  }
  useEffect(()=>()=>{if(request.current)void api.CancelFileSearch(id,request.current).catch(()=>{})},[id])
  function changeFilter(value:string){
    stopSearch();setFilter(value);select('');area.current?.scrollTo(0,0)
  }
  async function recursive(){
    if(!filter.trim()||busy||request.current)return
    const rid=crypto.randomUUID()
    request.current=rid
    setSearching(true);setSearchError('');select('');setResults(undefined)
    try{
      const found=await api.SearchFiles(id,rid,current,filter.trim())
      if(request.current!==rid)return
      setResults({...found,entries:found.entries??[]})
      area.current?.scrollTo(0,0)
    }catch(e){if(request.current===rid)setSearchError(errorText(e))}
    finally{if(request.current===rid){request.current='';setSearching(false)}}
  }
  function choose(key:string){
    select(key)
    requestAnimationFrame(()=>area.current?.querySelector('.entry.chosen')?.scrollIntoView({block:'nearest'}))
  }
  async function load(path:string,direction?:keyof History,highlight?:string){
    if(request.current)stopSearch()
    const seq=++serial.current
    setError('');setLoading(true)
    try{
      const next=await api.List(id,path)
      if(seq!==serial.current)return
      setListing(next);setDir(next.path)
      if(current!==next.path||highlight){
        setHistory(h=>navigate(h,current,next.path,direction))
        changeFilter('')
        if(highlight){
          if(next.entries.some(e=>e.name===highlight))locate.current=next.path.replace(/\/$/,'')+'/'+highlight
          else notify('此项目已移走或删除',true)
        }
      }
    }catch(e){if(seq===serial.current){setError(errorText(e));setDir(current)}}
    finally{if(seq===serial.current)setLoading(false)}
  }
  useLayoutEffect(()=>{
    if(locate.current){choose(locate.current);locate.current=''}
  },[listing])
  useEffect(()=>{
    if(results)stopSearch()
    void load(current)
  },[refresh])
  // Wails supports only one file drop callback per window. Bind it only to
  // the visible session, and accept drops only inside its remote panel.
  useEffect(()=>{
    if(!visible||!open||!canUpload||!rt)return
    rt.OnFileDrop((x,y,paths)=>{
      if(nativeDrag.current||document.querySelector('dialog[open]'))return
      if(!panel.current?.contains(document.elementFromPoint(x,y)))return
      api.UploadDrop(id,current,paths).catch(fail)
    },true)
    return ()=>rt?.OnFileDropOff()
  },[id,visible,open,canUpload,current])
  const enter=(name:string)=>load(current.replace(/\/$/,'')+'/'+name)
  function download(item:Entry){
    if(item.isDir)api.DownloadFolder(id,item.dir,item.name).catch(fail)
    else api.Download(id,item.dir,item.name).catch(fail)
  }
  function activate(item:Entry){
    if(busy)return
    if(item.isDir)load(fullPath(item))
    else if(item.isLink||item.size>4*1024*1024)download(item)
    else edit({dir:item.dir,name:item.name})
  }
  function resetDrag(){
    start.current=null
    setMoving(false)
    setOver(false)
  }
  function inZone(e:React.PointerEvent) {
    const r=localZone.current?.getBoundingClientRect()
    return !!r&&e.clientX>=r.left&&e.clientX<=r.right&&e.clientY>=r.top&&e.clientY<=r.bottom
  }
  function pointerMove(e:React.PointerEvent<HTMLButtonElement>){
    const d=start.current
    if(!d||d.pointer!==e.pointerId)return
    if(!(e.buttons&1)){resetDrag();return}
    if(!d.started&&Math.hypot(e.clientX-d.x,e.clientY-d.y)<6)return
    d.started=true
    setMoving(true)
    setOver(inZone(e))
    // Keep pointer capture until we need a real Windows drag. This allows an
    // in-app drop onto the explicit download target even on a maximized window.
    if(inZone(e))return
    if(e.clientX>24&&e.clientY>30&&e.clientX<innerWidth-12&&e.clientY<innerHeight-24)return
    e.preventDefault()
    nativeDrag.current=true
    resetDrag()
    if(e.currentTarget.hasPointerCapture(e.pointerId))e.currentTarget.releasePointerCapture(e.pointerId)
    api.DragOut(id,d.item.dir,d.item.name,d.item.isDir).catch(fail)
      .finally(()=>{nativeDrag.current=false})
  }
  const upload=(folder:boolean)=>{
    setMenu(false)
    if(folder)api.UploadFolder(id,current).catch(fail)
    else api.Upload(id,current).catch(fail)
  }
  return <div hidden={!open} ref={panel} className={'files'+(moving?' dragging':'')+(canUpload?' drop-ready':'')}
    onKeyDown={e=>{if(e.key==='Escape'&&!e.nativeEvent.isComposing){
      if(menu)setMenu(false)
      else if(searching||results)stopSearch()
      else if(filter&&e.target===fileSearch.current)changeFilter('')
      resetDrag()
    }}}>
    <div className="files-head"><FolderOpen/><b>远程文件</b><span>SFTP</span>
      <BookmarkButton profile={profile} current={current} go={dir=>void load(dir)} notify={notify} disabled={busy}/>
      <button title="新建文件夹" className="icon" disabled={!canUpload} onClick={()=>setFolder(true)}><FolderPlus/></button>
      <button title="刷新" className="icon" onClick={()=>results?recursive():load(current)} disabled={loading||searching}><RefreshCw className={loading?'spin':''}/></button>
    </div>
    <div className="path-field">
      <button title="后退" className="icon" disabled={busy||!history.back.length} onClick={()=>load(history.back.at(-1)!,'back')}><ArrowLeft/></button>
      <button title="前进" className="icon" disabled={busy||!history.forward.length} onClick={()=>load(history.forward.at(-1)!,'forward')}><ArrowRight/></button>
      <button title="用户主目录" className="icon" onClick={()=>load('')}><House/></button>
      <button title="上级目录" className="icon" disabled={busy||current==='/'} onClick={()=>enter('..')}><ArrowUp/></button>
      <input value={dir} title={current} aria-label="远程路径" placeholder="输入远程路径" onChange={e=>setDir(e.target.value)} spellCheck={false}
        onKeyDown={e=>{if(e.key==='Enter'&&!e.nativeEvent.isComposing)load(dir);if(e.key==='Escape')setDir(current)}}/>
    </div>
    <div className="file-query">
      <div className="name-filter"><Search/>
        <input ref={fileSearch} aria-label="查找远程文件" title="按名称查找文件和文件夹 (Ctrl+Shift+L)" placeholder="筛选当前目录" spellCheck={false}
          value={filter} onChange={e=>changeFilter(e.target.value)}
          onKeyDown={e=>{
            if(e.nativeEvent.isComposing||busy)return
            const index=entries.findIndex(v=>fullPath(v)===selected)
            if((e.key==='ArrowDown'||e.key==='ArrowUp')&&entries.length){
              e.preventDefault()
              const i=e.key==='ArrowDown'?index+1:index<=0?entries.length-1:index-1
              choose(fullPath(entries[i%entries.length]))
            }
            if(e.key==='Enter'&&!e.repeat){
              e.preventDefault()
              if(e.ctrlKey)recursive()
              else if(chosen)activate(chosen)
              else if(entries.length)choose(fullPath(entries[0]))
            }
          }}/>
        {filter&&<button className="icon" title="清空文件搜索" onClick={()=>{changeFilter('');fileSearch.current?.focus()}}><X/></button>}
      </div>
      <label className={'sort-order'+(order!=='name'?' sorted':'')} title={'排序方式 · '+({name:'名称',size:'大文件优先',modified:'最近修改'})[order]}>
        <ArrowDownWideNarrow/>
        <select aria-label="文件排序" value={order} onChange={e=>{setOrder(e.target.value as Order);area.current?.scrollTo(0,0)}}>
          <option value="name">按名称</option><option value="modified">最近修改</option><option value="size">大文件优先</option>
        </select>
      </label>
    </div>
    {filter.trim()&&<div className="file-matches">
      {searching?<><span role="status"><LoaderCircle className="spin"/>正在查找子目录…</span><button onClick={stopSearch}>取消查找</button></>
        :results?<><span role="status">含子目录 · {entries.length} 项</span><button onClick={stopSearch}>只看当前目录</button></>
        :<><span role="status">当前目录 · {entries.length} 项</span><button onClick={recursive} disabled={busy} title="按名称搜索当前目录及下级文件夹 (Ctrl+Enter)"><FolderSearch/>包含子目录</button></>}
    </div>}
    {(results?.limited||!!results?.skipped)&&<div className="file-search-note">{[results.limited?'已达搜索上限，仅显示部分结果':'',results.skipped?'已跳过 '+results.skipped+' 个目录':''].filter(Boolean).join('。')}</div>}
    {searchError&&<div className="file-error" role="alert">{searchError}<button onClick={recursive}>重试</button></div>}
    <div className="file-toolbar">
      <div className="upload-picker" onBlur={e=>{if(!e.currentTarget.contains(e.relatedTarget))setMenu(false)}}>
        <button className="secondary" disabled={!canUpload} title="上传文件" onClick={()=>upload(false)}><ArrowUpToLine/>上传</button>
        <button className="secondary" disabled={!canUpload} title="上传文件夹或文件" aria-expanded={menu} onClick={()=>setMenu(!menu)}><ChevronDown/></button>
        {menu&&<div className="upload-menu">
          <button onClick={()=>upload(false)}><ArrowUpToLine/>上传文件</button>
          <button onClick={()=>upload(true)}><FolderUp/>上传文件夹</button>
        </div>}
      </div>
      <button className="secondary" disabled={busy||!chosen||chosen.isDir||chosen.isLink} onClick={()=>chosen&&edit({dir:chosen.dir,name:chosen.name})}><FilePenLine/>编辑</button>
      <button className="secondary" disabled={busy||!chosen} onClick={()=>chosen&&download(chosen)}><Download/>下载</button>
    </div>
    {error&&<div className="file-error">{error}<button onClick={()=>load(current)}>重试</button></div>}
    <div className="listing" ref={area}>
      {!searching&&entries.map(item=><div key={fullPath(item)} className={results?'found-row':'file-row'}>
        <button title={fullPath(item)+'\n'+item.mode+'　'+readableTime(item.modified*1000)+'\n双击'+(item.isDir?'打开文件夹':item.isLink||item.size>4194304?'下载':'编辑')+'，拖出下载'}
        className={'entry'+(selected===fullPath(item)?' chosen':'')} disabled={busy} draggable={false}
        onPointerDown={e=>{
          if(busy||e.button!==0||!e.isPrimary||e.pointerType!=='mouse')return
          e.currentTarget.setPointerCapture(e.pointerId)
          start.current={x:e.clientX,y:e.clientY,pointer:e.pointerId,item,started:false}
          select(fullPath(item))
        }}
        onPointerMove={pointerMove}
        onPointerUp={e=>{
          const d=start.current
          if(d?.started&&d.pointer===e.pointerId&&inZone(e))download(d.item)
          resetDrag()
        }} onLostPointerCapture={resetDrag} onPointerCancel={resetDrag}
        onClick={()=>select(fullPath(item))} onDoubleClick={()=>activate(item)}
        onKeyDown={e=>{if(e.key==='Enter'){e.preventDefault();if(!e.repeat)activate(item)}}}>
        {item.isDir?<Folder className="folder"/>:item.isLink?<Link2/>:<File/>}
        <span>{item.name}{results&&<small>{item.dir}</small>}</span>
        {item.isDir?<ChevronRight/>:<small>{order==='modified'?readableTime(item.modified*1000):bytes(item.size)}</small>}
      </button>
      {results&&<button className="icon locate" disabled={busy} aria-label={'定位 '+fullPath(item)} title={'打开所在目录 '+item.dir} onClick={()=>load(item.dir,undefined,item.name)}><FolderOpen/></button>}
      </div>)}
      {!searching&&!entries.length&&!error&&<div className="empty-note">{loading?'正在加载…':filter.trim()?'没有匹配的文件或文件夹':'此目录为空'}</div>}
    </div>
    <button className={'local-zone'+(over?' over':'')} ref={localZone} disabled={!chosen||busy}
      title="将远程文件或文件夹拖到此处，选择本地保存位置" onClick={()=>chosen&&download(chosen)}>
      <Download/>{over?'松开并选择保存位置':moving?'拖至此处或资源管理器':'拖到这里下载到本地'}
    </button>
    <button className="file-status" onClick={showJobs}>
      {job?<>{pending.length} 项正在传输 <progress value={job.done} max={job.total||1}/></>:<>{entries.length} 项 <span>传输记录</span></>}<ChevronRight/>
    </button>
    <div className="drop-overlay"><FolderUp/><b>松开上传到当前目录</b><span>{current}</span></div>
    {folder&&<NewFolder dir={current} close={()=>setFolder(false)} create={async name=>{await api.Mkdir(id,current,name);load(current)}}/>}
  </div>
}
