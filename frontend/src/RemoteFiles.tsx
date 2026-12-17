import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { ArrowDownWideNarrow, ArrowLeft, ArrowRight, ArrowUp, ArrowUpToLine, ChevronDown, ChevronRight, Download, File, FilePenLine, Folder, FolderOpen, FolderPlus, FolderSearch, FolderUp, House, Link2, LoaderCircle, RefreshCw, Search, Server, X } from 'lucide-react'
import { api, rt, address, bytes, errorText, inProgress, readableTime, type Ask, type Job, type Profile, type Listing, type RemoteEntry, type SearchResult, type Notify, type Tab } from './api'
import { RemoteEditor } from './RemoteEditor'
import { NewFolder } from './Dialogs'
import { BookmarkButton } from './QuickTools'
import { fileRows, fullPath, navigate, type Order, type History } from './fileList'

type FileSearch=React.RefObject<HTMLInputElement|null>

// Keep one directory, navigation history and filter per SSH tab. An open
// editor survives a disconnect so the user can still copy a local draft.
export function RemoteFiles({tab,open,ask,notify,jobs,fileSearch}:{
  tab:Tab;open:boolean;ask:Ask;notify:Notify;jobs:Job[];fileSearch:FileSearch
}){
  const wire=tab.wire??tab.id
  const connected=tab.state==='connected'
  const [draft,setDraft]=useState<{dir:string;name:string}>()
  const [reload,setReload]=useState(0)
  const changes=jobs.filter(j=>j.session===wire&&j.upload&&!inProgress(j)).length
  return <>
    {connected&&<FilePane key={wire} profile={tab.profile} fileSearch={fileSearch} id={wire} open={open}
      refresh={changes+':'+reload} edit={setDraft} notify={notify}/>}
    {draft&&<RemoteEditor id={wire} dir={draft.dir} name={draft.name} online={connected} ask={ask}
      close={()=>setDraft(undefined)} saved={()=>setReload(n=>n+1)} download={()=>api.Download(wire,draft.dir,draft.name)
        .then(()=>setDraft(undefined)).catch(e=>notify(errorText(e),true))}/>}
  </>
}

type Entry = RemoteEntry
type Drag = {x:number;y:number;pointer:number;item:Entry;started:boolean}

function FilePane({id,profile,open,refresh,notify,edit,fileSearch}:{
  profile:Profile
  fileSearch:FileSearch
  id:string;open:boolean;refresh:string;notify:Notify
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
  const lastRefresh=useRef<string | null>(null)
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
      setListing({...next,entries:next.entries??[]});setDir(next.path)
      if(current!==next.path||highlight){
        setHistory(h=>navigate(h,current,next.path,direction))
        changeFilter('')
        if(highlight){
          if(next.entries?.some(e=>e.name===highlight))locate.current=next.path.replace(/\/$/,'')+'/'+highlight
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
    if(!open||lastRefresh.current===refresh)return
    lastRefresh.current=refresh
    if(results)stopSearch()
    void load(current)
  },[open,refresh])
  // Wails supports only one file drop callback per window. Bind it only to
  // the visible session, and accept drops only inside its remote panel.
  useEffect(()=>{
    if(!open||!canUpload||!rt)return
    rt.OnFileDrop((x,y,paths)=>{
      if(nativeDrag.current||document.querySelector('dialog[open]'))return
      if(!panel.current?.contains(document.elementFromPoint(x,y)))return
      api.UploadDrop(id,current,paths).catch(fail)
    },true)
    return ()=>rt?.OnFileDropOff()
  },[id,open,canUpload,current])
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
    <div className="files-head"><Server/><b title={address(profile)}>{profile.name||profile.host}</b><span>SFTP</span>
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
        <input ref={open?fileSearch:null} aria-label="查找远程文件" title="按名称查找文件和文件夹 (Ctrl+Shift+L)" placeholder="筛选当前目录" spellCheck={false}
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
    <div className="listing" ref={area} aria-label="远程文件列表" aria-busy={busy}>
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
    <div className="drop-overlay"><FolderUp/><b>松开上传到当前目录</b><span>{current}</span></div>
    {folder&&<NewFolder dir={current} close={()=>setFolder(false)} create={async name=>{await api.Mkdir(id,current,name);load(current)}}/>}
  </div>
}
