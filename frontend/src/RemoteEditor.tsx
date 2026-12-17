import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { AlertTriangle, Check, Copy, FilePenLine, LoaderCircle, RefreshCw, Save, X } from 'lucide-react'
import { api, rt, errorText, type Ask, type TextDocument } from './api'

type Props={
  id:string; dir:string; name:string; online:boolean; ask:Ask
  close:()=>void; saved:()=>void; download:()=>void
}

export function RemoteEditor({id,dir,name,online,ask,close,saved,download}:Props) {
  const box=useRef<HTMLDialogElement>(null)
  const area=useRef<HTMLTextAreaElement>(null)
  const [doc,setDoc]=useState<TextDocument>()
  const [content,setContent]=useState('')
  const [loading,setLoading]=useState(false)
  const [saving,setSaving]=useState(false)
  const [error,setError]=useState('')
  const [copied,setCopied]=useState(false)
  const [cursor,setCursor]=useState([1,1])
  const [scroll,setScroll]=useState(0)
  const [lines,setLines]=useState(1)
  const dirty=!!doc&&doc.content!==content
  const fullPath=dir.replace(/\/$/,'')+'/'+name
  const offset=Math.floor(scroll/22)
  const first=offset+1

  function cursorChange() {
    const t=area.current
    if(!t)return
    const end=t.selectionDirection==='backward'?t.selectionStart:t.selectionEnd
    const prefix=t.value.slice(0,end)
    setCursor([countLines(prefix),end-prefix.lastIndexOf('\n')])
  }

  async function load(){
    if(loading||saving||!online)return
    if(dirty&&!await ask({kind:'danger',title:'重新加载文件？',detail:'将用服务器上的版本替换当前未保存的内容。',action:'重新加载'}))return
    setLoading(true)
    try{
      const data=await api.ReadText(id,dir,name)
      setDoc(data);setContent(data.content);setLines(countLines(data.content));setError('')
      setScroll(0);setCursor([1,1])
      requestAnimationFrame(()=>{
        const t=area.current
        if(t){t.focus();t.setSelectionRange(0,0);t.scrollTo(0,0)}
      })
    }catch(e){setError(errorText(e))}
    finally{setLoading(false)}
  }
  useLayoutEffect(()=>{
    const d=box.current!
    d.showModal()
    api.EditorOpen(true)
    load()
    return ()=>{d.close();api.EditorOpen(false)}
  },[])
  useEffect(()=>{
    const t=area.current
    if(!t)return
    t.addEventListener('selectionchange',cursorChange)
    return ()=>t.removeEventListener('selectionchange',cursorChange)
  },[!!doc])

  async function save(){
    if(!doc||!dirty||loading||saving||!online)return
    setSaving(true)
    try{
      const data=await api.SaveText(id,dir,name,content,doc.revision)
      setDoc(data);setError('')
      saved()
    }catch(e){setError(errorText(e))}
    finally{setSaving(false);area.current?.focus()}
  }
  async function leave(){
    if(saving)return
    if(!dirty||await ask({kind:'danger',title:'放弃未保存的修改？',detail:'关闭后将丢失对「'+name+'」的修改。',action:'放弃修改'}))close()
  }
  async function copy(){
    try{
      await rt!.ClipboardSetText(content)
      setCopied(true)
      window.setTimeout(()=>setCopied(false),1800)
    }catch{setError('无法复制，请选中文本后使用 Ctrl+C')}
  }
  return <dialog ref={box} className="remote-editor" aria-label={'编辑 '+name} data-unsaved={dirty} data-saving={saving}
    onCancel={e=>{e.preventDefault();leave()}} onKeyDown={e=>{
      if(e.ctrlKey&&e.key.toLowerCase()==='s'){e.preventDefault();save()}
      if(e.ctrlKey&&e.key.toLowerCase()==='w'){e.preventDefault();leave()}
    }}>
    <div className="remote-editor-head">
      <FilePenLine/>
      <div className="edit-title"><b>{name}</b><span title={fullPath}>{fullPath}</span></div>
      <button className="icon" title={copied?'已复制':'复制全文'} disabled={!doc} onClick={copy}>{copied?<Check/>:<Copy/>}</button>
      <button className="icon" title="重新加载远程文件" disabled={saving||loading||!online} onClick={load}><RefreshCw className={loading?'spin':''}/></button>
      <button className="primary" disabled={!dirty||!online||loading||saving} onClick={save} title="保存到服务器 (Ctrl+S)">
        {saving?<LoaderCircle className="spin"/>:<Save/>}{saving?'保存中':'保存'}
      </button>
      <button className="icon" title="关闭编辑器" disabled={saving} onClick={leave}><X/></button>
    </div>
    {(!online||error)&&<div className="editor-warning" role="alert">
      <AlertTriangle/><span>{!online?'SSH 连接已断开。关闭前请复制需要保留的内容。':error}</span>
      {!doc&&online&&<button className="secondary" onClick={download}>下载文件</button>}
    </div>}
    {doc?<div className="text-view">
      <div className="numbers" aria-hidden style={{width:Math.max(52,String(lines).length*10+23)}}>
        <div style={{transform:'translateY('+(-(scroll%22))+'px)'}}>
          {Array.from({length:Math.min(140,Math.max(0,lines-offset))},(_,i)=><div key={first+i} className={first+i===cursor[0]?'current':''}>{first+i}</div>)}
        </div>
      </div>
      <textarea ref={area} aria-label="远程文件内容" value={content} spellCheck={false} autoCorrect="off" autoCapitalize="off"
        autoComplete="off" wrap="off" readOnly={saving||loading}
        onChange={e=>{setContent(e.target.value);setLines(countLines(e.target.value));cursorChange()}}
        onKeyDown={e=>{
          if(e.key==='Tab'&&!e.shiftKey&&!e.currentTarget.readOnly){
            e.preventDefault()
            document.execCommand('insertText',false,'\t')
          }
        }} onScroll={e=>setScroll(e.currentTarget.scrollTop)}/>
    </div>:<div className="empty-note">{loading?<><LoaderCircle className="spin"/>正在读取远程文件…</>:<>无法打开此文件</>}</div>}
    <div className="editor-status">
      <span className={dirty?'changed':''}>{!online?'已离线':saving?'正在保存到服务器':dirty?'● 未保存':doc?'已同步到服务器':''}</span>
      {doc&&<><span>第 {cursor[0]} 行，第 {cursor[1]} 列</span><span>{doc.encoding}</span><span>{doc.eol}</span><kbd>Ctrl + S</kbd></>}
    </div>
  </dialog>
}

function countLines(s:string) {
  let total=1
  for(let i=s.indexOf('\n');i!==-1;i=s.indexOf('\n',i+1))total++
  return total
}
