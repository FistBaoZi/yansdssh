import { useLayoutEffect, useRef, useState, type ReactNode, type FormEvent } from 'react'
import { AlertTriangle, ArrowDownToLine, ArrowUpFromLine, Check, ChevronRight, Eye, EyeOff, FolderOpen, Fingerprint, History, KeyRound, LockKeyhole, Minus, Plus, Server, Settings2, ShieldCheck, Trash2, X } from 'lucide-react'
import { api, address, bytes, errorText, inProgress, type Job, type Group, type Profile, type ConnectionAuth, type Prompt, type Library, type Ask, type Notify } from './api'

export function Dialog({title,icon,children,close,kind=''}:{title:string;icon:ReactNode;children:ReactNode;close:()=>void;kind?:string}) {
  const ref=useRef<HTMLDialogElement>(null)
  useLayoutEffect(()=>{
    const d=ref.current!
    d.showModal()
    d.querySelector<HTMLElement>('[data-initial]')?.focus()
    return ()=>d.close()
  },[])
  return <dialog ref={ref} className={kind} onCancel={e=>{e.preventDefault();close()}} aria-label={title}>
    <div className="dialog-head"><span>{icon}</span><h2>{title}</h2><button className="icon" title="关闭" onClick={close}><X/></button></div>
    {children}
  </dialog>
}

export type Edit={mode:'new'|'login'|'recent'|'edit';profile:Profile;replace?:string;splitWith?:string}
export function Editor({edit,groups,close,submit}:{
  edit:Edit;groups:Group[];close:()=>void;submit:(profile:Profile,save:boolean,secret?:ConnectionAuth)=>Promise<void>
}){
  const {mode}=edit
  const [p,setP]=useState(edit.profile)
  const [isKey,setKey]=useState(!!p.keyPath)
  const [secret,setSecret]=useState('')
  const [show,setShow]=useState(false)
  const [save,setSave]=useState(mode!=='login'&&mode!=='recent')
  const [remember,setRemember]=useState(true)
  const [manual,setManual]=useState(false)
  const sameTarget=!!p.id&&p.host===edit.profile.host&&p.port===edit.profile.port&&p.username===edit.profile.username&&
    isKey===!!edit.profile.keyPath&&(!isKey||p.keyPath===edit.profile.keyPath)
  const available=sameTarget&&!!edit.profile.saved
  const useSaved=available&&!manual&&mode==='login'
  const importedKey=p.keyPath===':yansdssh-key:'
  const [working,setWorking]=useState(false)
  const [error,setError]=useState('')
  const change=(u:Partial<Profile>)=>{if(!('name' in u)&&!('groupId' in u)){setSecret('');setShow(false)}setP({...p,...u});setError('')}
  function auth(key:boolean){
    if(isKey!==key){setSecret('');setShow(false);setKey(key);setError('')}
  }
  async function browse(){
    try{const file=await api.PickKey();if(file) change({keyPath:file})}
    catch{setError('无法打开私钥选择窗口')}
  }
  const isEdit=mode==='edit'
  const saved=!!p.id
  const recent=mode==='recent'
  const title=mode==='new'?'新建会话':isEdit?'编辑会话':recent?'连接最近主机':edit.replace?'重新连接':'连接主机'
  const login=mode==='login'||recent
  async function onSubmit(e:FormEvent,onlySave=false){
    e.preventDefault()
    const connect=!isEdit&&!onlySave
    if(!p.host.trim()||!p.username.trim())return setError('请填写主机地址和用户名')
    if(!Number.isInteger(p.port)||p.port<1||p.port>65535)return setError('端口应为 1 到 65535 之间的整数')
    if(isKey&&(!p.keyPath.trim()||(importedKey&&connect&&!useSaved)))return setError('请选择本机私钥文件')
    setWorking(true)
    try {
      await submit({...p,host:p.host.trim(),username:p.username.trim(),name:p.name.trim(),keyPath:isKey?p.keyPath:'',id:login&&!sameTarget?'':p.id,saved:useSaved},!connect||save,connect?{secret:useSaved?'':secret,remember,useSaved}:undefined)
    } catch(e){setError(errorText(e));setWorking(false)}
  }
  return <Dialog title={title} icon={<Server/>} close={close} kind="editor">
    <form onSubmit={e=>onSubmit(e)} noValidate autoComplete="off">
      <div className="form-body">
        {recent&&<p className="hint">{p.name&&p.name!==address(p)?p.name+' · ':''}{address(p)}</p>}
        {!recent&&(!login||save)&&<div className={groups.length?'profile-identity':''}>
          <label>会话名称<input data-initial={!login?'':undefined} value={p.name} maxLength={80} onChange={e=>change({name:e.target.value})} placeholder="选填，默认使用主机地址"/></label>
          {groups.length>0&&<label>所属分组<select value={p.groupId||''} onChange={e=>change({groupId:e.target.value})}>
            <option value="">未分组</option>
            {groups.map(g=><option key={g.id} value={g.id}>{g.name}</option>)}
          </select></label>}
        </div>}
        {!recent&&<div className="form-row">
          <label>主机地址<input placeholder="主机名或 IP 地址" value={p.host} onChange={e=>change({host:e.target.value})} spellCheck={false}/></label>
          <label>端口<input type="number" min="1" max="65535" value={p.port||''} onChange={e=>change({port:Number(e.target.value)})}/></label>
        </div>}
        {!recent&&<label>用户名<input value={p.username} onChange={e=>change({username:e.target.value})} placeholder="登录用户名" spellCheck={false}/></label>}
        <div className="field"><span>认证方式</span>
          <div className="segment">
            <button type="button" aria-pressed={!isKey} onClick={()=>auth(false)}><LockKeyhole/>密码</button>
            <button type="button" aria-pressed={isKey} onClick={()=>auth(true)}><KeyRound/>私钥</button>
          </div>
        </div>
        {isKey&&!useSaved&&<label>私钥文件<div className="adorn"><input placeholder={importedKey&&isEdit&&available?'已导入私钥，留空保留原凭据':'选择本机 OpenSSH 或 PEM 私钥'} value={importedKey?'':p.keyPath} onChange={e=>change({keyPath:e.target.value})} spellCheck={false}/><button type="button" className="icon" title="浏览私钥文件" onClick={browse}><FolderOpen/></button></div></label>}
        {useSaved&&<div className="saved-login"><ShieldCheck/><span>使用已保存的{isKey?'私钥':'密码'}</span><button type="button" className="subtle" onClick={()=>setManual(true)}>重新输入</button></div>}
        {!isEdit&&!useSaved&&<label>{isKey?'私钥口令':'密码'}<div className="adorn">
          <input type={show?'text':'password'} value={secret} autoComplete="new-password" data-initial={login?'':undefined}
            onChange={e=>setSecret(e.target.value)} placeholder={isKey?'未加密的私钥可留空':'输入登录密码'}/>
          <button type="button" className="icon" title={show?'隐藏内容':'显示内容'} onClick={()=>setShow(!show)}>{show?<EyeOff/>:<Eye/>}</button>
        </div></label>}
        {!isEdit&&!useSaved&&<div className="remember-row">
          <label className="check"><input type="checkbox" checked={remember} onChange={e=>setRemember(e.target.checked)}/>连接成功后加密保存{isKey?'私钥及口令':'密码'}</label>
          {available&&<button type="button" className="subtle" onClick={()=>{setSecret('');setManual(false)}}>使用已保存凭据</button>}
        </div>}
        {!saved&&!isEdit&&!remember&&<label className="check"><input type="checkbox" checked={save} onChange={()=>setSave(!save)}/>保存到会话列表</label>}
        {isEdit&&edit.profile.saved&&!sameTarget&&<div className="note">更改主机、端口、用户名或认证方式后，已保存的凭据将被移除。</div>}
        {!isEdit&&!useSaved&&<div className="note"><ShieldCheck/>{remember?(available?'连接成功后将替换此会话原有的凭据。':'凭据和连接信息将加密保存在本机。'):available?'仅本次使用新凭据，原有凭据保留。':'本次输入的凭据不会保存。'}</div>}
        {error&&<div className="error">{error}</div>}
      </div>
      <footer>
        <button type="button" className="secondary" onClick={close}>取消</button>
        {!login&&!isEdit&&<button className="secondary" type="button" onClick={e=>onSubmit(e,true)} disabled={working}>仅存配置</button>}
        <button type="submit" data-initial={useSaved?'':undefined} className="primary" disabled={working}>{isEdit?'保存修改':save&&!useSaved?'保存并连接':'连接'}</button>
      </footer>
    </form>
  </Dialog>
}

export function Question({item,answer}:{item:Prompt;answer:(v:boolean)=>void}){
  const trust=item.kind==='trust'
  const danger=item.kind==='danger'||item.kind==='overwrite'
  return <Dialog title={item.title} icon={trust?<Fingerprint/>:<AlertTriangle/>} close={()=>answer(false)} kind={'question '+(danger?'warn':'')}>
    <div className="form-body">
      <p>{item.detail}</p>
      {item.code&&<pre>{item.code}</pre>}
      {trust&&<p className="hint">请与服务器管理员核对上方主机指纹。信任后，烟神殿SSH将在每次连接前自动校验。</p>}
    </div>
    <footer><button className="secondary" data-initial onClick={()=>answer(false)}>取消</button>
      <button className={danger?'danger':'primary'} onClick={()=>answer(true)}>{item.action??(trust?'信任并连接':'确认覆盖')}</button></footer>
  </Dialog>
}

const shortcuts=[['新建会话','Ctrl + N'],['连接选中会话','Enter'],['编辑选中会话','F2'],['快速连接','Ctrl + L'],['搜索会话','Ctrl + K'],['筛选远程文件','Ctrl + Shift + L'],['在文件搜索框中查找子目录','Ctrl + Enter'],['关闭标签页','Ctrl + W'],['切换标签页','Ctrl + Tab'],['分屏或退出分屏','Ctrl + Shift + D'],['终端内查找','Ctrl + Shift + F'],['复制选中内容','Ctrl + Shift + C'],['粘贴到终端','Ctrl + Shift + V']]
export function Settings({library,close,reload,size,setSize,ask,notify,shortcutsFirst,autoRetry,setAutoRetry,theme,setTheme}:{
  autoRetry:boolean;setAutoRetry:(v:boolean)=>void
  theme:'dark'|'light'|'system';setTheme:(v:'dark'|'light'|'system')=>void
  library:Library;close:()=>void;reload:()=>void;size:number;setSize:(v:number)=>void;ask:Ask;notify:Notify;shortcutsFirst:boolean
}){
  const [page,setPage]=useState(shortcutsFirst?1:0)
  return <Dialog title="设置" icon={<Settings2/>} close={close} kind="settings">
    <div className="segment">{['终端','快捷键','主机指纹'].map((x,i)=><button key={i} onClick={()=>setPage(i)} aria-pressed={page===i}>{x}</button>)}</div>
    <div className="form-body">
      {page===0&&<>
        <label className="theme-setting">界面主题<select value={theme} onChange={e=>setTheme(e.target.value as 'dark'|'light'|'system')}>
          <option value="dark">深色</option><option value="light">浅色</option><option value="system">跟随系统</option>
        </select></label>
        <div className="setting-row">终端字号 <span className="adjust"><button title="缩小字号" className="icon" disabled={size<=11} onClick={()=>setSize(size-1)}><Minus/></button>{size}<button className="icon" title="增大字号" disabled={size>=26} onClick={()=>setSize(size+1)}><Plus/></button></span></div>
        <div className="sample" style={{fontSize:size}}><span>user@server</span>:<b>~</b>$ 你好，烟神殿SSH <i/></div>
        <div className="retry-setting">
          <label className="check"><input type="checkbox" checked={autoRetry} onChange={e=>setAutoRetry(e.target.checked)}/>网络中断后自动重连</label>
          <p className="hint">仅使用本次连接已保存的凭据，最多重试 3 次。新终端不会重放命令。</p>
        </div>
        <p className="hint">终端采用 UTF-8 编码。右键可复制选中的文字，未选中文字时可粘贴。</p>
      </>}
      {page===1&&<div className="shortcuts">{shortcuts.map(([k,v])=><div className="setting-row" key={k}>{k}<kbd>{v}</kbd></div>)}</div>}
      {page===2&&<>
        <p className="hint">已信任的服务器会保存在本机。若服务器更换密钥，请先核实新指纹，再移除旧记录。</p>
        {!library.trusted.length&&<div className="empty-note">暂无已信任的主机</div>}
        {library.trusted.map(k=><div key={k.address} className="key-row"><div><b>{k.address}</b> · {k.algorithm}</div><code>{k.fingerprint}</code>
          <button className="icon" title="移除主机指纹" onClick={async()=>{
            if(await ask({kind:'danger',title:'移除主机指纹？',detail:'下次连接 '+k.address+' 时需要重新核对指纹，并重新提供该主机的 SSH 凭据。',action:'移除'})){
              try{await api.ForgetKey(k);reload()}catch(e){notify(errorText(e),true)}
            }
          }}><Trash2/></button></div>)}
      </>}
    </div>
    <footer><button className="secondary" onClick={close}>完成</button></footer>
  </Dialog>
}

const states={waiting:'等待中',running:'正在传输',success:'已完成',cancelled:'已取消',failed:'传输失败'}
export function Transfers({jobs,close,clear,retried}:{jobs:Job[];close:()=>void;clear:()=>void;retried:(id:string)=>void}){
  const [retrying,setRetrying]=useState('')
  const [error,setError]=useState('')
  async function retry(job:Job){
    setError('');setRetrying(job.id)
    try{
      await api.RetryTransfer(job.id)
      retried(job.id)
    }catch(e){setError(errorText(e))}
    finally{setRetrying('')}
  }
  return <Dialog title="文件传输" icon={<History/>} close={close} kind="transfers">
    <div className="job-list">
      {!jobs.length&&<div className="empty-note"><FolderOpen/><strong>暂无传输记录</strong><p>连接主机后，可在远程文件面板上传或下载文件。</p></div>}
      {jobs.map(j=><div className={'job '+j.state} key={j.id}>
        <div className="job-head">{j.upload?<ArrowUpFromLine/>:<ArrowDownToLine/>}<b>{j.upload?'上传':'下载'}{j.folder?'文件夹':''}　{j.remote.split('/').pop()}</b><span>{j.explorer&&j.state==='success'?'已交给资源管理器':states[j.state]}</span>
          {j.state==='success'&&<Check/>}
          {inProgress(j)&&<button className="icon" title="取消传输" onClick={()=>api.CancelTransfer(j.id)}><X/></button>}
        </div>
        <div className="job-meta">{j.host}　·　{bytes(j.done)} / {bytes(j.total)}{!!j.resumed&&<span className="resumed">已续传 {bytes(j.resumed)}</span>}</div>
        <div className="job-meta path">{j.upload?j.local:j.remote} <ChevronRight/> {j.upload?j.remote:j.explorer?'Windows 资源管理器':j.local}</div>
        {j.message&&<div className="error">{j.message}</div>}
        {j.retried&&<span className="hint">已重新提交，进度见新任务</span>}
        {!j.retried&&!j.explorer&&(j.state==='failed'||j.state==='cancelled')&&<div className="transfer-retry">
          <span>自动核验已有断点</span>
          <button className="secondary" disabled={!!retrying} onClick={()=>retry(j)}>{retrying===j.id?'正在提交…':j.done?'继续传输':'重新传输'}</button>
        </div>}
        {inProgress(j)&&<progress max={j.total||1} value={j.done}/>}
      </div>)}
    </div>
    {error&&<div className="retry-error error" role="alert">{error}</div>}
    <footer><button className="secondary" disabled={!!retrying||!jobs.some(j=>!inProgress(j))} onClick={clear}>清除已结束的记录</button><button className="primary" onClick={close}>完成</button></footer>
  </Dialog>
}

export function NewFolder({dir,close,create}:{dir:string;close:()=>void;create:(name:string)=>Promise<void>}){
  const [name,setName]=useState('')
  const [error,setError]=useState('')
  const [busy,setBusy]=useState(false)
  return <Dialog title="新建远程文件夹" icon={<FolderOpen/>} close={close}>
    <form onSubmit={async e=>{
      e.preventDefault()
      setBusy(true)
      try{await create(name);close()}catch(e){setError(errorText(e));setBusy(false)}
    }}>
      <div className="form-body">
        <p className="hint">{dir}</p>
        <label>文件夹名称<input data-initial value={name} onChange={e=>setName(e.target.value)}/></label>
        {error&&<div className="error">{error}</div>}
      </div>
      <footer><button type="button" className="secondary" onClick={close}>取消</button><button className="primary" disabled={busy||!name.trim()}>创建</button></footer>
    </form>
  </Dialog>
}
export {address}
