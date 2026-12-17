import { useCallback, useEffect, useRef, useState } from 'react'
import { Check, CircleAlert, Download, LoaderCircle, RefreshCw } from 'lucide-react'
import { Dialog } from './Dialogs'
import { api, errorText, on, type Notify, type UpdateStatus } from './api'
import './update.css'

const refreshInterval=6*60*60*1000
const focusInterval=30*60*1000

export function AppUpdate({notify}:{notify:Notify}){
  const [status,setStatus]=useState<UpdateStatus>()
  const [error,setError]=useState('')
  const [checking,setChecking]=useState(false)
  const [progress,setProgress]=useState('')
  const [open,setOpen]=useState(false)
  const busy=useRef(false)
  const lastCheck=useRef(0)
  const announced=useRef('')

  const check=useCallback(async(automatic=false)=>{
    if(busy.current||!api)return
    busy.current=true
    lastCheck.current=Date.now()
    setChecking(true)
    setError('')
    setStatus(undefined)
    try{
      const result=await api.CheckForUpdates()
      setStatus(result)
      if(result.available&&announced.current!==result.build){
        announced.current=result.build
        if(automatic)notify('发现更新，可在左侧查看更新说明')
      }
    }catch(reason){
      setError(errorText(reason))
    }finally{
      busy.current=false
      setChecking(false)
    }
  },[notify])

  useEffect(()=>{void check(true)},[check])
  useEffect(()=>{
    if(open)return
    const timer=window.setInterval(()=>void check(true),refreshInterval)
    const onFocus=()=>{
      if(Date.now()-lastCheck.current>=focusInterval)void check(true)
    }
    window.addEventListener('focus',onFocus)
    return ()=>{
      window.clearInterval(timer)
      window.removeEventListener('focus',onFocus)
    }
  },[open,check])

  async function install(){
    if(!status?.available||busy.current)return
    busy.current=true
    setError('')
    setProgress('正在确认更新…')
    const off=on<string>('update-progress',text=>{if(text)setProgress(text)})
    try{
      await api.InstallUpdate(status.build)
      setProgress('校验通过，正在重启烟神殿SSH…')
    }catch(reason){
      busy.current=false
      setProgress('')
      setStatus(undefined)
      setError(errorText(reason))
    }finally{
      off()
    }
  }

  const available=status?.available
  const installing=!!progress
  const label=installing?'更新中…':checking?'检查中…':available?'发现更新':status?.build?'已是最新':'检查更新'
  const Icon=checking||installing?LoaderCircle:error?CircleAlert:available?Download:status?.build?Check:RefreshCw
  const title=label==='检查更新'?label:'检查更新，'+label
  const message=progress||(checking?'正在检查更新…':
    !api?'请在桌面客户端中检查更新。':
    available?'':status?.build?'已是最新。':'GitHub 暂未发布更新。')

  return <>
    <button className={'update-entry'+(available?' available':'')} title={title}
      aria-label={title} aria-haspopup="dialog" aria-expanded={open}
      onClick={()=>{
        setOpen(true)
        if((!available&&!error)||Date.now()-lastCheck.current>=focusInterval)void check()
      }}>
      <Icon aria-hidden="true" className={checking||installing?'spin':''}/>
      <span>{label}</span>
    </button>
    {open&&<Dialog title="检查更新" icon={<Download/>} close={()=>{if(!installing)setOpen(false)}}
      kind={'app-update-dialog'+(installing?' installing':'')}>
      <div className="form-body">
        {available&&<>
          <section className="update-notes">
            <h3>更新说明</h3>
            <p tabIndex={0}>{status.notes.trim()||'本次更新未附带说明。'}</p>
          </section>
          <p className="update-warning" id="update-warning">请先完成文件传输、结束拖拽，并保存和关闭远程编辑器。确认安装后，程序会在校验通过时断开 SSH 连接并重启。</p>
        </>}
        {error?<p className="error" role="alert">{error}</p>:
          <p className="update-message" role="status">{message}</p>}
      </div>
      <footer>
        <button className="subtle" disabled={!api||checking||installing} onClick={()=>void check()}>
          <RefreshCw aria-hidden="true"/>重新检查
        </button>
        <button className="secondary" data-initial disabled={installing} onClick={()=>setOpen(false)}>{available?'稍后':'关闭'}</button>
        {available&&<button className="primary" disabled={checking||installing} aria-describedby="update-warning" onClick={()=>void install()}>
          {installing?<LoaderCircle aria-hidden="true" className="spin"/>:<Download aria-hidden="true"/>}
          {installing?'正在更新…':'下载并安装'}
        </button>}
      </footer>
    </Dialog>}
  </>
}
