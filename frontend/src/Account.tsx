import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ArrowRight, Check, ChevronRight, Copy, Download, Eye, EyeOff, FileInput, FileLock2, FileOutput, KeyRound, LoaderCircle, LockKeyhole, Minus, RefreshCw, ShieldCheck, Square, Trash2, X } from 'lucide-react'
import { api, rt, address, errorText, type Ask, type ConfigImportResult, type Library, type Profile } from './api'
import { Dialog } from './Dialogs'
import { Landscape } from './Landscape'
import logo from '../../build/windows/logo.svg'
import './account.css'

function Password({label,name,hint,focus=false,disabled=false}:{
  label:string; name:string; hint?:string; focus?:boolean; disabled?:boolean
}){
  const [visible,setVisible]=useState(false)
  useEffect(()=>{if(disabled)setVisible(false)},[disabled])
  return <div className="account-field">
    <label htmlFor={'account-'+name}>{label}</label>
    <div className="adorn">
      <input id={'account-'+name} type={visible?'text':'password'} name={name}
        placeholder={hint??'请输入'+label} required spellCheck={false} autoComplete="new-password"
        autoFocus={focus} data-initial={focus?'':undefined} disabled={disabled}/>
      <button className="icon" type="button" disabled={disabled} title={(visible?'隐藏':'显示')+label}
        aria-pressed={visible} onClick={()=>setVisible(!visible)}>{visible?<EyeOff/>:<Eye/>}</button>
    </div>
  </div>
}

const minimum='至少 10 个非空白字符'
function validPassword(password:string,confirm:string) {
  if(Array.from(password.replace(/\s/gu,'')).length<10)return '密码需要'+minimum
  if(password!==confirm)return '两次输入的密码不一致，请重新确认'
  return ''
}
type Status=Awaited<ReturnType<typeof api.AuthStatus>>
export function UnlockScreen({onUnlock}:{onUnlock:()=>void}){
  const [status,setStatus]=useState<Status>()
  const [busy,setBusy]=useState(false)
  const [error,setError]=useState('')
  const [maximized,setMaximized]=useState(false)
  const [attempt,setAttempt]=useState(0)
  const setup=status?.configured===false

  useEffect(()=>{
    let live=true
    async function check(){
      try{
        if(!api)throw Error('请打开烟神殿SSH 桌面程序')
        const state=await api.AuthStatus()
        if(!live)return
        if(state.unlocked)onUnlock()
        else setStatus(state)
      }catch(e){if(live)setError(errorText(e))}
    }
    check()
    const resize=()=>rt?.WindowIsMaximised().then(v=>{if(live)setMaximized(v)})
    resize()
    window.addEventListener('resize',resize)
    return ()=>{live=false;window.removeEventListener('resize',resize)}
  },[attempt,onUnlock])

  async function submit(e:FormEvent<HTMLFormElement>){
    e.preventDefault()
    if(!status||busy)return
    const form=e.currentTarget
    const data=new FormData(form)
    const password=String(data.get('admin')??'')
    if(!password)return setError('请输入管理员密码')
    if(setup){
      const message=validPassword(password,String(data.get('confirm')??''))
      if(message)return setError(message)
    }
    setBusy(true);setError('')
    try{
      if(setup)await api.SetAdminPassword(password)
      else await api.Unlock(password)
      form.reset()
      onUnlock()
    }catch(e){
      setError(errorText(e))
      form.reset()
      const field=form.elements.namedItem('admin') as HTMLInputElement
      requestAnimationFrame(()=>field.focus())
    }finally{setBusy(false)}
  }
  return <div className="auth-screen">
    <header className="chrome">
      <div className="brand"><img src={logo} alt=""/><b>烟神殿<span>SSH</span></b></div>
      <div className="drag"/>
      <button className="win" title="最小化" onClick={()=>rt?.WindowMinimise()}><Minus/></button>
      <button className="win" title={maximized?'还原':'最大化'} onClick={()=>rt?.WindowToggleMaximise()}>{maximized?<Copy/>:<Square/>}</button>
      <button className="win quit" title="关闭" onClick={()=>rt?.Quit()}><X/></button>
    </header>
    <div className="auth-view">
      <Landscape/>
      <div className="auth-column">
        <div className="auth-intro"><span><ShieldCheck/></span>本机加密保护</div>
        <h1>{!status?'打开烟神殿SSH':setup?'设置管理员密码':'解锁烟神殿SSH'}</h1>
        {status?<form onSubmit={submit} autoComplete="off" noValidate onInput={()=>setError('')}>
          <p>{setup?'此密码用于加密本机的会话和 SSH 凭据。每次打开烟神殿SSH 时都需要输入。':'输入管理员密码，访问本机的会话和 SSH 凭据。'}</p>
          <Password label="管理员密码" name="admin" hint={setup?minimum:undefined} focus disabled={busy}/>
          {setup&&<Password label="确认管理员密码" name="confirm" hint="再次输入管理员密码" disabled={busy}/>}
          {error&&<div className="error" role="alert">{error}</div>}
          <button className="primary" disabled={busy} type="submit">{busy?<LoaderCircle className="spin"/>:null}
            {busy?(setup?'正在设置…':'正在解锁…'):setup?'设置并进入':'解锁'}{!busy&&<ArrowRight/>}
          </button>
          {setup&&<div className="auth-reminder"><LockKeyhole/>忘记管理员密码后，将无法恢复加密数据。</div>}
        </form>:error?<div className="auth-unavailable"><p className="error" role="alert">{error}</p>
          <button className="secondary" onClick={()=>{setError('');setAttempt(n=>n+1)}}><RefreshCw/>重新尝试</button></div>:
          <p className="auth-loading" role="status"><LoaderCircle className="spin"/>正在读取安全设置…</p>}
      </div>
    </div>
  </div>
}

export function SessionPassword({profile,close}:{profile:Profile;close:()=>void}){
  const [password,setPassword]=useState('')
  const [busy,setBusy]=useState(false)
  const [error,setError]=useState('')

  useEffect(()=>{
    if(!password)return
    const hide=()=>setPassword('')
    const timer=window.setTimeout(hide,30000)
    window.addEventListener('blur',hide)
    return ()=>{
      window.clearTimeout(timer)
      window.removeEventListener('blur',hide)
    }
  },[password])

  async function verify(e:FormEvent<HTMLFormElement>){
    e.preventDefault()
    if(busy)return
    const field=e.currentTarget.elements.namedItem('admin') as HTMLInputElement
    const current=field.value
    if(!current){field.focus();setError('请输入管理员密码');return}
    field.value=''
    setBusy(true)
    setError('')
    try{
      const secret=await api.ViewPassword(current,profile)
      if(field.isConnected&&document.hasFocus())setPassword(secret)
    }catch(reason){
      setError(errorText(reason))
      requestAnimationFrame(()=>field.focus())
    }finally{setBusy(false)}
  }

  return <Dialog title="查看密码" icon={<KeyRound/>} close={close} kind="session-password">
    <div className="form-body">
      <div className="credential-row"><LockKeyhole/><ServerName profile={profile}/></div>
      {password?<>
        <div className="field">SSH 密码
          <pre tabIndex={0} aria-label="SSH 密码" dir="ltr">{password}</pre>
        </div>
        <p className="hint">30 秒后或切换到其他窗口时自动隐藏。</p>
      </>:<form id="view-password" autoComplete="off" noValidate onSubmit={verify} onInput={()=>setError('')}>
        <Password label="管理员密码" name="admin" hint="输入管理员密码以查看 SSH 密码" focus disabled={busy}/>
        {error&&<p className="error" role="alert">{error}</p>}
      </form>}
    </div>
    <footer>
      <button className="secondary" type="button" onClick={close}>{password?'关闭':'取消'}</button>
      {!password&&<button className="primary" type="submit" form="view-password" disabled={busy}>
        {busy?<LoaderCircle className="spin"/>:<Eye/>}{busy?'正在验证…':'查看密码'}
      </button>}
    </footer>
  </Dialog>
}

type SecurityProps={
  library:Library; ask:Ask; close:()=>void; lock:()=>Promise<void>; reload:()=>void
}
type Page='credentials'|'export'|'password'|'backup'|'restore'

function importMessage(result:ConfigImportResult){
  const {profiles,groups,credentials,commands,bookmarks,skipped,conflicts}=result
  let message='已导入 '+profiles+' 个会话、'+credentials+' 项凭据、'+groups+' 个分组、'+commands+' 条常用命令和 '+bookmarks+' 个目录书签。'
  if(skipped)message+='已跳过 '+skipped+' 个已有会话。'
  if(conflicts)message+='因主机指纹冲突跳过 '+conflicts+' 个会话。'
  return message
}

export function Security({library,ask,close,lock,reload}:SecurityProps){
  const [page,setPage]=useState<Page>('credentials')
  const [selected,setSelected]=useState<string[]>([])
  const [error,setError]=useState('')
  const [message,setMessage]=useState('')
  const [busy,setBusy]=useState(false)
  const [path,setPath]=useState('')
  const [generation,setGeneration]=useState(0)
  const saved=library.profiles.filter(p=>p.saved)
  const eligible=saved.filter(p=>!p.keyPath)
  const ids=eligible.filter(p=>selected.includes(p.id)).map(p=>p.id)
  const selectAll=useRef<HTMLInputElement>(null)
  const exporting=page==='export'
  const backup=page==='backup'
  const restore=page==='restore'
  const migrating=backup||restore
  const passwordLabel=backup?'备份密码':exporting?'导出密码':'新管理员密码'
  const submitLabel=restore?'选择文件并导入':backup?'加密导出配置':exporting?'加密导出':'保存修改'
  const SubmitIcon=restore?FileInput:backup?FileOutput:exporting?Download:LockKeyhole
  const formID='account-security'

  useEffect(()=>{
    if(selectAll.current)selectAll.current.indeterminate=ids.length>0&&ids.length<eligible.length
  },[page,ids.length,eligible.length])
  function go(next:Page){
    if(next===page||busy)return
    setPage(next);setMessage('');setError('');setPath('');setSelected([])
  }
  async function forget(p:Profile){
    const type=p.keyPath?'私钥及口令':'密码'
    const ok=await ask({kind:'danger',title:'移除已保存的'+type+'？',detail:'将移除「'+p.name+'」的'+type+'。会话设置将保留，下次连接时需要重新提供凭据。',code:address(p),action:'移除'})
    if(!ok)return
    setError('');setMessage('');setBusy(true)
    try{
      await api.ForgetCredential(p.id)
      await reload()
      setMessage('已移除「'+p.name+'」的'+type)
    }catch(e){setError(errorText(e))}
    finally{setBusy(false)}
  }
  async function submit(e:FormEvent<HTMLFormElement>){
    e.preventDefault()
    if(busy||page==='credentials')return
    const form=e.currentTarget
    const data=new FormData(form)
    const current=String(data.get('current')??'')
    const next=String(data.get('next')??'')
    const confirm=String(data.get('confirm')??'')
    setMessage('');setPath('');setError('')
    if(exporting&&!ids.length)return setError('请选择要导出的账号')
    if(restore){
      if(!next)return setError('请输入导出配置时设置的备份密码')
    }else{
      if(!current)return setError('请输入当前管理员密码')
      const validation=validPassword(next,confirm)
      if(validation)return setError(validation)
      if(current===next)return setError(page==='password'?'新旧管理员密码不能相同':'请使用与管理员密码不同的'+passwordLabel)
    }
    setBusy(true)
    try{
      if(restore){
        const result=await api.ImportConfig(next)
        if(result)await reload()
        setMessage(result?importMessage(result):'已取消导入')
      }else if(backup){
        const savedPath=await api.ExportConfig(current,next)
        setPath(savedPath)
        setMessage(savedPath?'已加密导出。将文件复制到新电脑，在「导入配置」中输入备份密码即可。':'已取消导出')
      }else if(exporting){
        const savedPath=await api.ExportPasswords(current,next,ids)
        setPath(savedPath)
        setMessage(savedPath?'已导出 '+ids.length+' 个账号，请使用导出密码在 KeePassXC 中打开。':'已取消导出')
        if(savedPath)setSelected([])
      }else{
        await api.ChangePassword(current,next)
        setMessage('管理员密码已更新，下次解锁请使用新密码。')
      }
      setGeneration(n=>n+1)
    }catch(e){
      setError(errorText(e))
      const field=form.elements.namedItem(restore?'next':'current') as HTMLInputElement
      field.value=''
      requestAnimationFrame(()=>field.focus())
    }finally{setBusy(false)}
  }
  const ready=!exporting||eligible.length>0
  return <Dialog title="安全设置" icon={<ShieldCheck/>} close={()=>{if(!busy)close()}} kind="account-dialog">
    <div className="segment">
      <button disabled={busy} aria-pressed={page==='credentials'} onClick={()=>go('credentials')}>已保存凭据</button>
      <button disabled={busy} aria-pressed={migrating} onClick={()=>{if(!migrating)go(library.profiles.length?'backup':'restore')}}>配置迁移</button>
      <button disabled={busy} aria-pressed={exporting} onClick={()=>go('export')}>导出账号密码</button>
      <button disabled={busy} aria-pressed={page==='password'} onClick={()=>go('password')}>修改管理员密码</button>
    </div>
    <div className="account-scroll" key={page}>
      {page==='credentials'?<>
        <div className="credential-header"><span>已加密保存 {saved.length} 项</span><ShieldCheck/></div>
        {saved.length?<div className="credential-list">{saved.map(p=>
          <div key={p.id} className="credential-row">
            {p.keyPath?<KeyRound/>:<LockKeyhole/>}
            <ServerName profile={p}/>
            <small>{p.keyPath?'私钥':'密码'}</small>
            <button className="icon" title={'移除「'+p.name+'」的凭据'} disabled={busy} onClick={()=>forget(p)}><Trash2/></button>
          </div>)}</div>:
          <div className="empty-note"><KeyRound/>暂未保存 SSH 凭据</div>}
      </>:<>
        {migrating&&<>
          <div className="migration-actions" role="group" aria-label="配置迁移方式">
            <button disabled={busy} aria-pressed={backup} onClick={()=>go('backup')}><FileOutput/>导出配置</button>
            <button disabled={busy} aria-pressed={restore} onClick={()=>go('restore')}><FileInput/>导入配置</button>
          </div>
          <div className="migration-info">
            {backup?<>
              <p>将 {library.profiles.length} 个会话和 {saved.length} 项已保存凭据加密为 .yansdssh 文件。</p>
              <p className="hint">包含分组、收藏、常用命令、目录书签、主机指纹和已保存的 SSH 密码、私钥及口令。请单独保管备份密码。未保存的凭据需在新电脑上重新提供。</p>
            </>:<>
              <p>请输入导出时设置的备份密码，再选择可信的 .yansdssh 文件。</p>
              <p className="hint">导入时会合并配置，保留本机已有配置和管理员密码。重复会话和主机指纹冲突的会话会自动跳过。</p>
            </>}
          </div>
        </>}
        {exporting&&<>
          <p className="hint">勾选要备份的 SSH 账号和密码，使用独立密码加密为 KeePass 文件（.kdbx）。私钥、私钥口令和管理员密码均不导出。</p>
          {ready?<><div className="credential-header">
            <label className="check"><input ref={selectAll} type="checkbox" checked={ids.length===eligible.length} disabled={busy}
              onChange={e=>setSelected(e.target.checked?eligible.map(p=>p.id):[])}/>全选</label>
            <small>已选 {ids.length} / {eligible.length}</small>
          </div>
          <div className="credential-list export-list">
            {eligible.map(p=><label className="credential-row check" key={p.id}>
              <input type="checkbox" disabled={busy} checked={selected.includes(p.id)}
                onChange={e=>setSelected(e.target.checked?[...ids,p.id]:ids.filter(id=>id!==p.id))}/>
              <ServerName profile={p}/>
            </label>)}
          </div></>:<div className="empty-note"><FileLock2/>暂无可导出的密码账号</div>}
        </>}
        {ready&&<form id={formID} key={page+generation} className="account-passwords" autoComplete="off" noValidate onSubmit={submit}
          onInput={()=>{setError('');setMessage('');setPath('')}}>
          {restore?<Password label="备份密码" name="next" disabled={busy} focus={!message}/>:<>
            <Password label="当前管理员密码" name="current" disabled={busy} focus={!exporting&&!message}/>
            <div className="account-pair">
              <Password label={passwordLabel} name="next" hint={minimum} disabled={busy}/>
              <Password label={'确认'+passwordLabel} name="confirm" hint="再次输入密码" disabled={busy}/>
            </div>
            {page==='password'&&<p className="hint">修改管理员密码后，已导出的文件仍需使用原导出密码打开。</p>}
          </>}
        </form>}
      </>}
    </div>
    {(message||error)&&<div className="account-feedback">
      {error?<span className="error" role="alert">{error}</span>:<div role="status">
        <span>{!message.startsWith('已取消')&&<Check/>}{message}</span>{path&&<code>{path}</code>}
      </div>}
    </div>}
    <footer>
      <button className="subtle" type="button" disabled={busy} onClick={()=>{close();void lock()}}><LockKeyhole/>锁定</button>
      <button className="secondary" type="button" onClick={close} disabled={busy}>关闭</button>
      {page==='credentials'?<button className="primary" disabled={busy||!eligible.length} onClick={()=>go('export')}>导出账号密码<ChevronRight/></button>:
        <button className="primary" type="submit" form={formID} disabled={busy||(exporting&&!ids.length)}>
          {busy?<LoaderCircle className="spin"/>:<SubmitIcon/>}
          {busy?'正在处理…':submitLabel}
        </button>}
    </footer>
  </Dialog>
}

function ServerName({profile}:{profile:Profile}){
  return <span className="account-server"><b title={profile.name}>{profile.name}</b><small title={address(profile)}>{address(profile)}</small></span>
}
