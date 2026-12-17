import { createRoot } from 'react-dom/client'
import { useCallback, useEffect, useRef, useState } from 'react'
import { Activity, ArrowRight, ArrowUpDown, BookmarkPlus, Check, ChevronRight, CircleAlert, Clock3, Copy, History, House, Keyboard, LayoutGrid, Minus, Monitor, PanelLeft, Plus, Settings, ShieldCheck, Square, SquareTerminal, Trash2, UserRound, X } from 'lucide-react'
import { SessionDirectory, type DirectoryHandle } from './SessionDirectory'
import { api, rt, address, defaults, errorText, initial, inProgress, on, readableTime, type Ask, type Job, type Library, type Profile, type Prompt, type Tab } from './api'
import { Editor, Question, Settings as Preferences, Transfers, type Edit } from './Dialogs'
import { Workspace } from './Workspace'
import type { TerminalChange } from './Reconnect'
import { UnlockScreen, Security } from './Account'
import type { ConnectionAuth } from './api'
import { Landscape } from './Landscape'
import { AppUpdate } from './AppUpdate'
import logo from '../../build/windows/logo.svg'
import './style.css'

function Gate(){
  const [unlocked,setUnlocked]=useState(false)
  const open=useCallback(()=>setUnlocked(true),[])
  return unlocked?<App locked={()=>setUnlocked(false)}/>:<UnlockScreen onUnlock={open}/>
}
function App({locked}:{locked:()=>void}){
  const [library,setLibrary]=useState<Library>(initial)
  const [tabs,setTabs]=useState<Tab[]>([])
  const [active,setActive]=useState('')
  const [panes,setPanes]=useState<string[]>([])
  const [autoRetry,setAutoRetry]=useState(()=>localStorage.getItem('auto-retry')!=='off')
  const splitting=!!active&&panes.length>1
  function activate(id:string){
    setActive(id)
    if(id)setPanes(prev=>{
      if(prev.length<2||prev.includes(id))return prev
      if(prev.length<4)return [...prev,id]
      return prev.map((v,i)=>v===active||(!active&&i===3)?id:v)
    })
  }
  function toggleSplit(){
    if(splitting){setPanes([]);return}
    const ids=tabs.map(t=>t.id)
    const first=active||ids[0]
    if(!first)return
    if(ids.length===1){
      const p=tabs[0].profile
      if(!p.saved){setEdit({mode:'login',profile:p,splitWith:first});return}
      void submit(p,false,{useSaved:true,secret:'',remember:false},first)
      return
    }
    setPanes([first,...ids.filter(id=>id!==first)].slice(0,4))
    setActive(first)
  }
  const [edit,setEdit]=useState<Edit>()
  const [dialog,setDialog]=useState<'settings'|'shortcuts'|'transfers'|'security'>()
  const [prompts,setPrompts]=useState<Prompt[]>([])
  const [jobs,setJobs]=useState<Job[]>([])
  const [toast,setToast]=useState({message:'',failure:false})
  const [side,setSide]=useState(true)
  const [maximized,setMaximized]=useState(false)
  const [fontSize,setFontSize]=useState(()=>Math.max(11,Math.min(26,Number(localStorage.getItem('terminal-size'))||15)))
  const [quick,setQuick]=useState(defaults)
  const [invalid,setInvalid]=useState('')
  const host=useRef<HTMLInputElement>(null)
  const port=useRef<HTMLInputElement>(null)
  const username=useRef<HTMLInputElement>(null)
  const directory=useRef<DirectoryHandle>(null)
  const tabBar=useRef<HTMLDivElement>(null)
  const secrets=useRef(new Map<string,ConnectionAuth>())
  const [authError,setAuthError]=useState('')
  const toastTimer=useRef<number>(0)
  const notify=useCallback((message:string,failure=false)=>{
    setToast({message,failure})
    clearTimeout(toastTimer.current)
    toastTimer.current=window.setTimeout(()=>setToast({message:'',failure:false}),failure?5500:2600)
  },[])
  const ask:Ask=useCallback(q=>new Promise<boolean>(answer=>{
    const id=crypto.randomUUID()
    setPrompts(prev=>[...prev,{...q,id,answer}])
  }),[])
  const reload=useCallback(async()=>{
    if(!api)return
    try{
      const data=await api.Library()
      setLibrary({groups:data.groups??[],profiles:data.profiles??[],recent:data.recent??[],trusted:data.trusted??[]})
    }catch(e){setAuthError(errorText(e))}
  },[])
  useEffect(()=>{
    reload()
    const checkSize=()=>rt?.WindowIsMaximised().then(setMaximized)
    checkSize()
    window.addEventListener('resize',checkSize)
    const off=[
      on<Prompt>('ask',item=>setPrompts(prev=>[...prev,item])),
      on<string>('dismiss',id=>setPrompts(prev=>prev.filter(x=>x.id!==id))),
      on<string>('warning',msg=>notify(msg,true)),
      on('request-exit',async()=>{
        if(document.querySelector('[data-saving="true"]'))return
        const draft=!!document.querySelector('[data-unsaved="true"]')
        if(await ask({kind:'danger',title:'退出烟神殿SSH？',detail:(draft?'未保存的编辑内容将丢失。':'')+'所有连接将断开，正在传输的文件会中止。',action:draft?'放弃修改并退出':'断开并退出'}))api.Exit()
      }),
      on<Job>('transfer',job=>{
        setJobs(prev=>{
          if(prev.some(j=>j.id===job.id))return prev.map(j=>j.id===job.id?job:j)
          return [job,...prev]
        })
        if(!inProgress(job)){
          const file=job.remote.split('/').pop()
          const msg=job.state==='success'?(job.upload?'上传完成':job.explorer?'已交给资源管理器':'下载完成'):job.message||'传输已取消'
          notify(msg+' · '+file,job.state==='failed')
        }
      })
    ]
    return ()=>{off.forEach(f=>f());window.removeEventListener('resize',checkSize)}
  },[reload,ask,notify])

  useEffect(()=>{
    tabBar.current?.querySelector('.selected')?.scrollIntoView({block:'nearest',inline:'nearest'})
  },[active])
  const newProfile=()=>setEdit({mode:'new',profile:defaults})
  const searchProfiles=()=>{setSide(true);requestAnimationFrame(()=>directory.current?.search())}
  async function lock(){
    if((tabs.some(t=>t.state!=='closed')||jobs.some(inProgress))&&!await ask({kind:'danger',title:'锁定烟神殿SSH？',detail:'当前 SSH 连接会断开，进行中的传输会取消。',action:'锁定'}))return
    try{
      await api.Logout()
      secrets.current.clear()
      locked()
    }catch(e){notify(errorText(e),true)}
  }
  const login=(profile:Profile,replace?:string)=>{
    const matches=library.profiles.filter(p=>p.host.toLowerCase()===profile.host.trim().toLowerCase()&&p.port===profile.port&&p.username===profile.username.trim())
    const saved=matches.find(p=>p.id===profile.id)??(matches.length===1&&!profile.id?matches[0]:undefined)
    setEdit({mode:'login',replace,profile:saved??{...profile,id:'',saved:false}})
  }
  async function submit(p:Profile,save:boolean,secret?:ConnectionAuth,splitWith?:string){
    if(!api)throw Error('请在烟神殿SSH 桌面程序中使用连接和保存功能')
    if(save){
      p=await api.SaveProfile(p)
      await reload()
      directory.current?.reveal(p)
      if(secret===undefined)notify('会话已保存')
    }
    if(secret!==undefined){
      const id=crypto.randomUUID()
      secrets.current.set(id,secret)
      const tab:Tab={id,profile:p,state:'connecting'}
      const old=edit?.replace
      setTabs(prev=>old&&prev.some(t=>t.id===old)?prev.map(t=>t.id===old?tab:t):[...prev,tab])
      const other=splitWith??edit?.splitWith
      if(other){
        setPanes([other,id])
        setActive(id)
      }else if(old){
        setPanes(prev=>prev.map(v=>v===old?id:v))
        setActive(id)
      }else activate(id)
    }
    setEdit(undefined)
  }
  function connectProfile(p:Profile){
    if(!p.saved)return login(p)
    void submit(p,false,{useSaved:true,secret:'',remember:false}).catch(e=>notify(errorText(e),true))
  }
  const update=useCallback((id:string,state:Tab['state'],change:TerminalChange={})=>{
    setTabs(prev=>prev.map(t=>t.id===id?{...t,state,error:undefined,...change}:t))
    reload()
  },[reload])
  async function closeTab(id:string){
    const t=tabs.find(t=>t.id===id)
    if(!t)return
    const busy=jobs.some(j=>j.session===(t.wire??id)&&inProgress(j))
    if(t.state==='connected'&&!await ask({kind:'danger',title:'断开此连接？',detail:address(t.profile)+(busy?' 的文件传输也将停止。':' 的终端将被关闭。'),action:'断开连接'}))return
    secrets.current.delete(id)
    setTabs(prev=>prev.filter(t=>t.id!==id))
    const remaining=panes.filter(v=>v!==id)
    setPanes(remaining.length<2?[]:remaining)
    if(active===id)setActive(remaining[0]??tabs[tabs.indexOf(t)-1]?.id??tabs[tabs.indexOf(t)+1]?.id??'')
  }
  async function remove(p:Profile){
    if(await ask({kind:'danger',title:'删除已保存的会话？',detail:'将删除“'+p.name+'”'+(p.saved?'及其已保存的凭据':'')+'，已打开的连接不会断开。',action:'删除'})){
      try{await api.DeleteProfile(p.id);reload()}catch(e){notify(errorText(e),true)}
    }
  }
  useEffect(()=>{
    const handle=(e:KeyboardEvent)=>{
      if(e.ctrlKey&&e.shiftKey&&!e.altKey&&e.key.toLowerCase()==='d'){
        e.preventDefault()
        e.stopPropagation()
        if(!e.repeat&&!document.querySelector('dialog[open]'))toggleSplit()
        return
      }
      if(!e.ctrlKey||e.altKey||e.shiftKey)return
      const key=e.key.toLowerCase()
      if(['r','p','s','o','n','l','k','w','tab'].includes(key))e.preventDefault()
      if(document.querySelector('dialog[open]'))return
      if(key==='n')newProfile()
      if(key==='k')searchProfiles()
      if(key==='l'){setActive('');requestAnimationFrame(()=>host.current?.focus())}
      if(key==='w'&&active)closeTab(active)
      if(key==='tab'){
        const ids=['',...tabs.map(t=>t.id)]
        activate(ids[(ids.indexOf(active)+1)%ids.length])
      }
    }
    window.addEventListener('keydown',handle,true)
    return ()=>window.removeEventListener('keydown',handle,true)
  })

  const running=jobs.filter(inProgress).length
  const total=tabs.filter(t=>t.state==='connected').length
  const prompt=prompts[0]
  return <div className={'app'+(side?'':' collapsed')}>
    <header className="chrome">
      <div className="brand"><img src={logo} alt=""/><b>烟神殿<span>SSH</span></b>
        <button className="icon" title={side?'收起会话栏':'展开会话栏'} onClick={()=>setSide(!side)}><PanelLeft/></button>
      </div>
      <div className="tabs" ref={tabBar} onWheel={e=>{e.currentTarget.scrollLeft+=e.deltaY}}>
        <button className={'tab home-tab'+(!active?' selected':'')} onClick={()=>setActive('')}><House/>首页</button>
        {tabs.map(t=><div key={t.id} className={'tab'+(active===t.id?' selected':splitting&&panes.includes(t.id)?' paired':'')}>
          <button className="tab-name" title={address(t.profile)} onClick={()=>activate(t.id)}><i className={'dot '+t.state}/><span>{t.profile.name||t.profile.host}</span></button>
          <button className="icon" title="关闭标签页" onClick={()=>closeTab(t.id)}><X/></button>
        </div>)}
      </div>
      <button className="icon add-tab" title="新建会话 (Ctrl+N)" onClick={newProfile}><Plus/></button>
      <button className="icon split-toggle" title={splitting?'退出分屏 (Ctrl+Shift+D)':tabs.length===1?'新开同一会话并分屏 (Ctrl+Shift+D)':'终端分屏 (Ctrl+Shift+D)'} disabled={!tabs.length} aria-pressed={splitting} onClick={toggleSplit}><LayoutGrid/></button>
      <div className="drag"/>
      <button className="account-access" title="安全设置" onClick={()=>setDialog('security')}><ShieldCheck/>安全设置</button>
      <button className="icon" title="快捷键" onClick={()=>setDialog('shortcuts')}><Keyboard/></button>
      <button className="icon" title="设置" onClick={()=>setDialog('settings')}><Settings/></button>
      <i className="sep"/>
      <button className="win" title="最小化" onClick={()=>rt?.WindowMinimise()}><Minus/></button>
      <button className="win" title={maximized?'还原':'最大化'} onClick={()=>rt?.WindowToggleMaximise()}>{maximized?<Copy/>:<Square/>}</button>
      <button className="win quit" title="关闭" onClick={()=>rt?.Quit()}><X/></button>
    </header>
    <aside className="sidebar">
      <SessionDirectory ref={directory} library={library} connect={connectProfile} options={login}
        edit={setEdit} remove={remove} reload={reload} ask={ask} notify={notify}/>
      <AppUpdate notify={notify}/>
      <button className="transfer-button" onClick={()=>setDialog('transfers')}><ArrowUpDown/>文件传输{running>0&&<span>{running}</span>}<ChevronRight/></button>
      <div className="online"><Activity/><span>{total} 个活动连接</span></div>
    </aside>
    <main className={splitting?'split-panes panes-'+panes.length:''}>
      <div className="home" hidden={!!active}>
        <div className="hero">
          <Landscape/>
          <div className="hero-content">
            <h1>快速连接</h1>
            <form className="quick" noValidate onSubmit={e=>{
              e.preventDefault()
              if(!quick.host.trim()){host.current?.focus();return setInvalid('请输入主机地址')}
              if(!Number.isInteger(quick.port)||quick.port<1||quick.port>65535){port.current?.focus();return setInvalid('端口应为 1 到 65535 之间的整数')}
              if(!quick.username.trim()){username.current?.focus();return setInvalid('请输入用户名')}
              login(quick)
            }} onChange={()=>setInvalid('')}>
              <label><span><Monitor/>主机地址</span><input ref={host} value={quick.host} autoComplete="off" spellCheck={false} onChange={e=>setQuick({...quick,host:e.target.value})} placeholder="主机名或 IP 地址"/></label>
              <label><span><span className="hash">#</span>端口</span><input ref={port} type="number" value={quick.port||''} onChange={e=>setQuick({...quick,port:Number(e.target.value)})}/></label>
              <label><span><UserRound/>用户名</span><input ref={username} autoComplete="off" spellCheck={false} value={quick.username} onChange={e=>setQuick({...quick,username:e.target.value})} placeholder="输入用户名"/></label>
              <button className="primary">连接<ArrowRight/></button>
            </form>
            {(invalid||authError)&&<div className="error quick-error">{invalid||authError}</div>}
          </div>
        </div>
        <div className="recent">
          <div className="recent-head"><History/><h2>最近连接</h2>
            {!!library.recent.length&&<button className="subtle" onClick={async()=>{
              if(await ask({kind:'danger',title:'清空最近连接？',detail:'仅清除最近连接记录，保留已保存的会话和主机指纹。',action:'清空'})){
                try{await api.ClearRecent();reload()}catch(e){notify(errorText(e),true)}
              }
            }}><Trash2/>清空记录</button>}
          </div>
          {library.recent.length?
            <div className="recents">{library.recent.map(p=><div key={address(p)} className="recent-item">
              <button className="reopen" onClick={()=>login(p)}>
                <span className="terminal-icon"><SquareTerminal/></span>
                <b>{p.name}</b><span>{address(p)}</span><time>{readableTime(p.lastUsed)}</time>
              </button>
              {!library.profiles.some(v=>v.id===p.id&&v.host===p.host&&v.port===p.port&&v.username===p.username)&&<button className="icon" title="保存为会话" onClick={()=>setEdit({mode:'new',profile:{...p,id:''}})}><BookmarkPlus/></button>}
              <button className="icon" title="重新连接" onClick={()=>login(p)}><ArrowRight/></button>
            </div>)}</div>:
            <div className="no-recent">
              <div className="history-art"><div className="sheet-back"/><div className="sheet"><i/><i/><i/><SquareTerminal/></div><div className="clock"><Clock3/></div></div>
              <b>暂无连接记录</b><p>连接成功后，即可在这里快速重连</p>
            </div>}
        </div>
        <div className="hints">
          <button onClick={newProfile}>新建会话 <kbd>Ctrl</kbd><kbd>N</kbd></button>
          <button onClick={()=>host.current?.focus()}>快速连接 <kbd>Ctrl</kbd><kbd>L</kbd></button>
          <button onClick={searchProfiles}>搜索会话 <kbd>Ctrl</kbd><kbd>K</kbd></button>
        </div>
      </div>
      {tabs.map(t=><Workspace key={t.id} tab={t} visible={splitting?panes.includes(t.id):active===t.id} focused={active===t.id}
        split={splitting} position={panes.indexOf(t.id)} focus={()=>setActive(t.id)} autoRetry={autoRetry}
        update={update} secrets={secrets.current} ask={ask} notify={notify}
        size={fontSize} close={()=>closeTab(t.id)} reconnect={()=>login(t.profile,t.id)} showJobs={()=>setDialog('transfers')} jobs={jobs.filter(j=>j.session===(t.wire??t.id))}/>)}
    </main>
    {edit&&<Editor edit={edit} groups={library.groups} close={()=>setEdit(undefined)} submit={submit}/>}
    {dialog==='security'&&<Security library={library} ask={ask} close={()=>setDialog(undefined)} reload={reload} lock={lock}/>}
    {(dialog==='settings'||dialog==='shortcuts')&&<Preferences library={library} reload={reload} close={()=>setDialog(undefined)} size={fontSize}
      autoRetry={autoRetry} setAutoRetry={v=>{setAutoRetry(v);localStorage.setItem('auto-retry',v?'on':'off')}}
      setSize={s=>{setFontSize(s);localStorage.setItem('terminal-size',String(s))}} ask={ask} notify={notify} shortcutsFirst={dialog==='shortcuts'}/>}
    {dialog==='transfers'&&<Transfers jobs={jobs} retried={id=>setJobs(prev=>prev.map(j=>j.id===id?{...j,retried:true}:j))} close={()=>setDialog(undefined)} clear={()=>{
      void api.ClearRetryJobs(jobs.filter(j=>!inProgress(j)).map(j=>j.id))
      setJobs(prev=>prev.filter(inProgress))
    }}/>}
    {prompt&&<Question key={prompt.id} item={prompt} answer={v=>{
      if(prompt.answer)prompt.answer(v)
      else api.Decide(prompt.id,v)
      setPrompts(prev=>prev.filter(q=>q.id!==prompt.id))
    }}/>}
    {toast.message&&<div role="status" className={'toast'+(toast.failure?' failure':'')}>{toast.failure?<CircleAlert/>:<Check/>}<span>{toast.message}</span><button className="icon" title="关闭提示" onClick={()=>setToast({message:'',failure:false})}><X/></button></div>}
  </div>
}

createRoot(document.getElementById('root')!).render(<Gate/>)
