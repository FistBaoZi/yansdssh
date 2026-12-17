import { useEffect, useState, type FormEvent } from 'react'
import { createPortal, flushSync } from 'react-dom'
import { ArrowRight, Bookmark, BookmarkCheck, BookmarkPlus, Folder, Pencil, Plus, SquareTerminal, Trash2 } from 'lucide-react'
import { address, api, errorText, type Notify, type Profile } from './api'
import { Dialog } from './Dialogs'
import './quickTools.css'

type Command={id:string;name:string;text:string}
type CommandProps={send:(text:string)=>void;notify:Notify;disabled?:boolean}
type BookmarkProps={profile:Profile;current:string;go:(dir:string)=>void;notify:Notify;disabled?:boolean}

const tools=api as typeof api & {
  ListCommands():Promise<Command[]>
  SaveCommand(id:string,name:string,text:string):Promise<void>
  DeleteCommand(id:string):Promise<void>
  ListBookmarks(profile:Profile):Promise<string[]>
  SetBookmark(profile:Profile,dir:string,saved:boolean):Promise<void>
}

function useItems<T>(read:()=>Promise<T[]>) {
  const [items,setItems]=useState<T[]>([])
  const [busy,setBusy]=useState(true)
  const [error,setError]=useState('')
  useEffect(()=>{
    let live=true
    read().then(next=>{if(live)setItems(next??[])})
      .catch(e=>{if(live)setError(errorText(e))}).finally(()=>{if(live)setBusy(false)})
    return ()=>{live=false}
  },[])
  async function change(write:()=>Promise<void>,done?:()=>void){
    if(busy)return
    setError('')
    setBusy(true)
    try{
      await write()
      done?.()
      setItems(await read()??[])
    }catch(e){setError(errorText(e))}
    finally{setBusy(false)}
  }
  return {items,busy,error,setError,change}
}

// Render dialogs outside the terminal/file toolbars so their layout and
// drag handlers do not affect field hit testing or window-level shortcuts.
export function CommandButton(props:CommandProps){
  const [open,setOpen]=useState(false)
  return <>
    <button className="icon" title="常用命令" disabled={props.disabled} onClick={()=>setOpen(true)}><SquareTerminal/></button>
    {open&&createPortal(<CommandDialog {...props} close={()=>setOpen(false)}/>,document.body)}
  </>
}

const invalidLine=/[\p{Cc}\p{Zl}\p{Zp}\p{Bidi_Control}]/u
function CommandDialog({send,notify,disabled,close}:CommandProps&{close:()=>void}){
  const {items,busy,error,setError,change}=useItems(()=>tools.ListCommands())
  const [query,setQuery]=useState('')
  const [draft,setDraft]=useState<Command>()
  const [removing,setRemoving]=useState<Command>()
  const words=query.trim().toLowerCase().split(/\s+/)
  const filtered=items.filter(c=>words.every(w=>(c.name+' '+c.text).toLowerCase().includes(w)))
  function reset(){
    setError('');setDraft(undefined);setRemoving(undefined)
  }
  function insert(c:Command){
    if(disabled||busy)return
    if(!c.text.trim()||invalidLine.test(c.text))return setError('命令含有换行或控制字符，请编辑后再使用')
    // Close the modal before the terminal attempts to restore keyboard focus.
    flushSync(close)
    send(c.text)
  }
  function save(e:FormEvent){
    e.preventDefault()
    if(!draft||busy)return
    if(!draft.name.trim())return setError('请输入命令名称')
    if(!draft.text.trim()||invalidLine.test(draft.text))return setError('请输入单行命令，不能含换行或控制字符')
    void change(()=>tools.SaveCommand(draft.id,draft.name.trim(),draft.text),()=>{reset();setQuery('')})
  }
  const title=draft?(draft.id?'编辑命令':'添加命令'):removing?'删除命令？':'常用命令'
  return <Dialog key={title} title={title} icon={<SquareTerminal/>} kind="quick-tools" close={()=>{if(!busy)(draft||removing?reset():close())}}>
    {draft?<form onSubmit={save} autoComplete="off">
      <div className="form-body">
        <label>命令名称<input data-initial maxLength={64} placeholder="例如 查看磁盘空间" value={draft.name} disabled={busy}
          onChange={e=>{setDraft({...draft,name:e.target.value});setError('')}}/></label>
        <label>命令内容<textarea rows={3} maxLength={4096} placeholder="例如 df -h" spellCheck={false} value={draft.text} disabled={busy}
          onChange={e=>{setDraft({...draft,text:e.target.value});setError('')}}/></label>
        <p className="hint">只支持单行命令。请勿在命令中保存密码或令牌。</p>
        {error&&<div role="alert" className="error">{error}</div>}
      </div>
      <footer><button type="button" className="secondary" disabled={busy} onClick={reset}>取消</button>
        <button className="primary" disabled={busy} type="submit">保存命令</button></footer>
    </form>:removing?<>
      <div className="form-body">
        <p>将从常用命令中删除“{removing.name}”。</p>
        {error&&<div className="error" role="alert">{error}</div>}
      </div>
      <footer><button className="secondary" data-initial disabled={busy} onClick={reset}>取消</button>
        <button className="danger" disabled={busy} onClick={()=>change(()=>tools.DeleteCommand(removing.id),()=>{reset();notify('已删除常用命令')})}>删除</button></footer>
    </>:<>
      <div className="form-body">
        <div className="quick-actions">
          <input data-initial value={query} aria-label="搜索常用命令" placeholder="搜索名称或命令内容" spellCheck={false} autoComplete="off" onChange={e=>setQuery(e.target.value)}/>
          <button className="primary" disabled={busy} onClick={()=>{reset();setDraft({id:'',name:'',text:''})}}><Plus/>添加命令</button>
        </div>
        {error&&<div role="alert" className="error">{error}</div>}
        <div className="quick-items">
          {filtered.map(c=><div className="quick-item" key={c.id}>
            <button className="quick-pick" disabled={busy||disabled} title={'填入终端 · '+c.text} onClick={()=>insert(c)}>
              <div><b>{c.name}</b><code>{c.text}</code></div><ArrowRight/>
            </button>
            <button title="编辑命令" className="icon" disabled={busy} onClick={()=>{reset();setDraft(c)}}><Pencil/></button>
            <button title="删除命令" className="icon remove" disabled={busy} onClick={()=>{reset();setRemoving(c)}}><Trash2/></button>
          </div>)}
          {!filtered.length&&!error&&<p className="empty-note">{busy?'正在读取…':items.length?'没有匹配的命令':'暂无常用命令，点击上方“添加命令”开始收藏'}</p>}
        </div>
        <p className="hint">单击命令填入当前终端。检查输入后，按 Enter 执行。</p>
      </div>
    </>}
  </Dialog>
}

export function BookmarkButton(props:BookmarkProps){
  const [open,setOpen]=useState(false)
  return <>
    <button className="icon" title="目录书签" disabled={props.disabled} onClick={()=>setOpen(true)}><Bookmark/></button>
    {open&&createPortal(<BookmarkDialog {...props} close={()=>setOpen(false)}/>,document.body)}
  </>
}

function BookmarkDialog({profile,current,go,notify,disabled,close}:BookmarkProps&{close:()=>void}){
  const {items,busy,error,change}=useItems(()=>tools.ListBookmarks(profile))
  const [query,setQuery]=useState('')
  const saved=items.includes(current)
  const rows=items.filter(dir=>dir.toLowerCase().includes(query.trim().toLowerCase()))
  function mark(dir:string,value:boolean){
    void change(()=>tools.SetBookmark(profile,dir,value),()=>{
      if(value)setQuery('')
      notify(value?'已添加目录书签':'已移除目录书签')
    })
  }
  return <Dialog title="目录书签" icon={<Bookmark/>} kind="quick-tools" close={()=>{if(!busy)close()}}>
    <div className="form-body">
      <div className="quick-actions">
        <div className="quick-location"><small>{address(profile)}</small><code title={current}>{current||'尚未打开目录'}</code></div>
        <button className={saved?'secondary':'primary'} disabled={busy||disabled||!current} onClick={()=>mark(current,!saved)}>
          {saved?<><BookmarkCheck/>移除当前书签</>:<><BookmarkPlus/>收藏当前目录</>}
        </button>
      </div>
      <input aria-label="搜索目录书签" data-initial placeholder="搜索目录路径" spellCheck={false} autoComplete="off" value={query} onChange={e=>setQuery(e.target.value)}/>
      {error&&<div role="alert" className="error">{error}</div>}
      <div className="quick-items">
        {rows.map(dir=><div key={dir} className="quick-item">
          <button title={'打开 '+dir} aria-label={'打开 '+dir} disabled={busy||disabled} className="quick-pick" onClick={()=>{close();go(dir)}}>
            <Folder/><code>{dir}</code>{dir===current?<small>当前</small>:<ArrowRight/>}
          </button>
          <button title="移除书签" className="icon remove" disabled={busy} onClick={()=>mark(dir,false)}><Trash2/></button>
        </div>)}
        {!rows.length&&!error&&<p className="empty-note">{busy?'正在读取…':items.length?'没有匹配的目录':'此服务器账号暂无书签'}</p>}
      </div>
      <p className="hint">单击路径打开目录。移除书签会保留服务器上的文件。</p>
    </div>
  </Dialog>
}
