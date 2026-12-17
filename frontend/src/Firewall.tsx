import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { ArrowDownToLine, ArrowUpFromLine, Ban, ChevronRight, ListRestart, LoaderCircle, Plus, Search, ShieldAlert } from 'lucide-react'
import { api, errorText, monitorClock, type FirewallReport, type LoginHistory, type Prompt } from './api'
import { Dialog } from './Dialogs'

const scope='UFW 将拒绝所选 IP 对当前服务器所有端口、所有协议的入站访问，直到解除封禁。'
type View='login'|'ufw'|undefined
const checking='检查 SSH 登录'

// The two views use one snapshot and one operation slot per open connection.
// Don't let a delayed read overwrite a write or allow a retry on uncertain state.
export function useFirewall(view:View,id:string){
  const [data,setData]=useState<FirewallReport>()
  const [history,setHistory]=useState<LoginHistory>()
  const [enabled,setEnabled]=useState<boolean>()
  const [loadedView,setLoadedView]=useState<View>()
  const [error,setError]=useState('')
  const [message,setMessage]=useState('')
  const [busy,setBusy]=useState('')
  const [time,setTime]=useState('')
  const [prompt,setPrompt]=useState<Prompt>()
  const pending=useRef(false)
  const confirming=useRef(false)
  const mounted=useRef(false)
  useLayoutEffect(()=>{
    mounted.current=true
    return ()=>{mounted.current=false}
  },[])
  const operate=useCallback(async(name:string,run:()=>Promise<void>,remote=true)=>{
    if(!mounted.current||pending.current||confirming.current)return
    pending.current=true
    setBusy(name)
    setError('')
    setMessage('')
    try{
      await run()
      if(mounted.current&&remote)setTime(monitorClock.format())
    }catch(e){
      if(!mounted.current)return
      setError(errorText(e))
      if(remote)setData(prev=>prev&&{...prev,active:false,notice:'请刷新并核对服务器的 UFW 状态。'})
    }finally{
      pending.current=false
      if(mounted.current)setBusy('')
    }
  },[])
  // The backend performs the entire check, including any automatic blocks.
  const check=useCallback(async()=>{
    const result=await api.CheckLoginProtection(id)
    if(!mounted.current)return
    setHistory(result.history)
    setEnabled(result.enabled)
    setData(result.firewall)
    setMessage(result.firewall.message)
  },[id])
  const refresh=useCallback(()=>{
    if(view==='login')return operate(checking,check)
    if(view==='ufw')return operate('读取 UFW',async()=>{
      const status=await api.FirewallStatus(id)
      if(mounted.current)setData(status)
    })
  },[id,view,operate,check])
  // Wait for a previous view's request when switching pages during a read.
  useEffect(()=>{
    if(!view){setLoadedView(undefined);return}
    if(loadedView===view||busy||prompt)return
    setLoadedView(view)
    void refresh()
  },[view,loadedView,busy,prompt,refresh])
  useLayoutEffect(()=>{
    if(view!=='login'||!enabled||loadedView!==view)return
    const timer=window.setInterval(refresh,30000)
    return ()=>window.clearInterval(timer)
  },[view,loadedView,enabled,refresh])

  const stale=loadedView!==view||!!busy||!!prompt
  function toggleAutoBlock(){
    if(view!=='login'||enabled===undefined||stale)return
    const next=!enabled
    void operate(next?'开启自动封禁':'关闭自动封禁',async()=>{
      await api.SetAutoBlock(id,next)
      if(!mounted.current)return
      setEnabled(next)
      if(next)await check()
      else setMessage('已关闭自动封禁，已有封禁仍然保留。')
    },next)
  }

  const rules=data?.rules??[]
  const local=data?.local??[]
  const ruleByIP=new Map(rules.map(rule=>[rule.source,rule]))
  const protectedIPs=new Set(data?.protectedIPs)
  function protectedReason(ip:string){
    if(ip===data?.clientIP)return '当前连接'
    if(ip===data?.serverIP)return '服务器自身'
    return protectedIPs.has(ip)?'受保护':''
  }
  function blockCandidate(source:string){
    return !!source&&!ruleByIP.has(source)&&!protectedReason(source)
  }
  const writable=!!(view&&data?.active&&data.clientIP&&data.serverIP)&&!stale&&!error
  function confirm(title:string,detail:string,code:string,action:string,run:()=>void){
    if(pending.current||confirming.current)return
    confirming.current=true
    setPrompt({kind:'danger',id:'firewall',title,detail,code,action,answer:ok=>{
      if(!confirming.current||!mounted.current)return
      confirming.current=false
      setPrompt(undefined)
      if(ok)run()
    }})
  }
  function change(name:string,request:()=>Promise<FirewallReport>,fallback:string){
    if(!writable)return
    void operate(name,async()=>{
      const result=await request()
      if(!mounted.current)return
      setData(result)
      setMessage(result.message||fallback)
    })
  }
  function apply(source:string,blocked:boolean){
    if(!source||blocked&&!blockCandidate(source))return
    const name=(blocked?'拉黑 ':'解除封禁 ')+source
    change(name,()=>api.SetIPBlocked(id,source,blocked),'已'+name)
  }
  function block(source:string,successes:number){
    if(successes){
      confirm('该 IP 有成功登录记录', '近期有 '+successes+' 次成功登录，可能是多人共用的出口。'+scope,
        data?.session+'\n'+source,'仍要拉黑',()=>apply(source,true))
    }else apply(source,true)
  }
  function blockSources(candidates:Map<string,number>,kind:'suspects'|'invalid'){
    if(!writable||!candidates.size)return
    const sources=[...candidates.keys()]
    const risky=sources.filter(ip=>candidates.get(ip))
    const request=()=>kind==='invalid'?api.BlockInvalidIPs(id,sources,risky):api.BlockSuspects(id,sources)
    const run=()=>change('拉黑 '+sources.length+' 个 IP',request,'批量拉黑完成，请核对服务器规则。')
    if(!risky.length)return run()
    confirm('有 '+risky.length+' 个 IP 曾成功登录',
      '即将拉黑 '+sources.length+' 个 IP，其中有成功登录记录的来源可能是多人共用的出口。'+scope,
      data?.session+'\n'+sources.map(ip=>ip+(candidates.get(ip)?'  （有成功登录记录）':'')).join('\n'),
      '仍要拉黑',run)
  }
  function unblock(source:string){
    confirm('解除当前服务器上的封禁？','只移除本工具在当前服务器上添加的规则。本机记录会保留，下次同步或自动检查时可能重新封禁。',
      data?.session+'\n'+source,'解除封禁',()=>apply(source,false))
  }
  function sync(sources:string[],accepted:Set<string>){
    if(!writable||!sources.length)return
    const risky=sources.filter(ip=>accepted.has(ip))
    const warning=risky.length?'其中 '+risky.length+' 个 IP 有成功登录记录，请先核对。':''
    confirm('同步 '+sources.length+' 个 IP 到当前服务器？',
      '同步范围包含搜索结果外的待同步 IP。将拒绝下列来源访问当前服务器的全部入站端口和协议，保留已有规则。'+warning,
      data?.session+'\n'+sources.map(ip=>ip+(accepted.has(ip)?'  （有成功登录记录）':'')).join('\n'),
      '确认同步',()=>change('同步封禁',()=>api.SyncBlockedIPs(id,sources),'同步完成，请核对服务器规则。'))
  }
  function forget(source:string){
    confirm('移除本机记录？','只从本机封禁库移除该 IP，所有服务器上的规则保持不变。',source,'移除记录',
      ()=>void operate('移除本机记录',async()=>{
        const local=await api.ForgetBlockedIP(source)
        setData(prev=>prev&&{...prev,local})
        setMessage('已从本机封禁库移除 '+source)
      },false))
  }
  const importIPs=()=>operate('导入 TXT',async()=>{
    const imported=await api.ImportBlockedIPs()
    if(!imported)return
    setData(prev=>prev&&{...prev,local:imported})
    setMessage('本机封禁库新增 '+Math.max(0,imported.length-local.length)+' 个 IP，未修改服务器。')
  },false)
  const exportIPs=()=>operate('导出 TXT',async()=>{
    const path=await api.ExportBlockedIPs()
    if(path)setMessage('已导出本机封禁库到 '+path)
  },false)
  const loading=busy==='读取 UFW'||busy===checking||!!view&&view!==loadedView
  return {data,history,enabled,toggleAutoBlock,local,rules,ruleByIP,protectedReason,error,message,busy,time,loading,writing:!!busy&&!loading,writable,prompt,
    refresh,blockCandidate,block,blockSources,unblock,sync,forget,importIPs,exportIPs}
}

export type Firewall=ReturnType<typeof useFirewall>

function Feedback({firewall:f}:{firewall:Firewall}){
  const info=f.busy?'正在'+f.busy+'…':f.message
  return <>
    {info&&<p className="ufw-info" role="status">{f.busy&&<LoaderCircle className="spin"/>}{info}</p>}
    {f.error&&<p className="error" role="alert">{f.error}</p>}
    {f.data?.notice&&<p className="history-notice">{f.data.notice}</p>}
  </>
}

function RuleState({source,firewall:f}:{source:string;firewall:Firewall}){
  const rule=f.ruleByIP.get(source)
  if(!f.data?.active)return <>未核对</>
  if(rule?.shadowed)return <span className="ufw-warn" title="可能被前面的放行规则覆盖，请核对 UFW 规则原文">需核对顺序</span>
  if(rule)return <span className="ufw-ok">{rule.managed?'已拉黑':'外部封禁'}</span>
  return <>{f.protectedReason(source)||'待同步'}</>
}

export function LoginBlock({source,successes,firewall:f}:{
  source:string;successes:number;firewall:Firewall
}){
  if(!source)return <>—</>
  if(!f.blockCandidate(source))return <RuleState source={source} firewall={f}/>
  return <button className="block-ip" aria-label={'拉黑 '+source} title={scope} disabled={!f.writable}
    onClick={()=>f.block(source,successes)}><Ban/>拉黑</button>
}

export function LoginActions({rows,kind,firewall:f,filtered}:{
  rows:{source:string;successes:number}[];kind?:'suspects'|'invalid';firewall:Firewall;filtered:boolean
}){
  const candidates=new Map<string,number>()
  for(const {source,successes} of rows){
    if(f.blockCandidate(source))candidates.set(source,Math.max(successes,candidates.get(source)??0))
  }
  return <>
    <div className="ufw-scope">
      <ShieldAlert/><span>拉黑将封禁全部入站端口和协议，直至手动解封，并记入本机库。{kind&&filtered&&'一键拉黑仅处理搜索结果。'}</span>
      {kind&&<button className="block-ip" disabled={!f.writable||!candidates.size}
        title={kind==='invalid'?'只拉黑出现过无效账号的来源 IP，跳过已封禁和受保护的 IP':'跳过已封禁和受保护的 IP'} onClick={()=>f.blockSources(candidates,kind)}>
        <Ban/>{kind==='invalid'?'一键拉黑无效账号 IP':'一键拉黑'}{f.writable?' ('+candidates.size+')':''}
      </button>}
    </div>
    <Feedback firewall={f}/>
  </>
}

export function SuspectList({rows,firewall:f,filtered}:{
  rows:LoginHistory['suspects'];firewall:Firewall;filtered:boolean
}){
  return <div className="report-scroll">
      {rows.length?<table className="login-table suspects" aria-label="疑似暴力破解来源">
        <thead><tr><th>来源 IP</th><th>失败 / 10 分钟峰值</th><th>尝试账号</th><th>最近失败（北京时间）</th><th>UFW 操作</th></tr></thead>
        <tbody>{rows.map(row=>{
          const {source,successes}=row
          const users=row.users?.join('、')||'—'
          return <tr key={source}>
            <td dir="ltr">{source}{successes>0&&<small className="ufw-warn">曾成功登录 {successes} 次</small>}</td>
            <td><b>{row.failures}</b> / {row.peak}</td>
            <td><bdi title={users}>{users}</bdi></td><td dir="ltr">{row.lastTime}</td>
            <td><LoginBlock source={source} successes={successes} firewall={f}/></td>
          </tr>
        })}</tbody>
      </table>:<p className="empty-note" role="status">{filtered?'没有符合筛选条件的来源。':'近期记录中没有达到标记条件的来源。'}</p>}
    </div>
}

function AddIP({firewall:f,accepted,close}:{firewall:Firewall;accepted:Set<string>;close:()=>void}){
  const [input,setInput]=useState('')
  const ip=input.trim().toLowerCase()
  const reason=f.protectedReason(ip)
  const invalid=reason?'该 IP 受保护，无法拉黑。':f.ruleByIP.has(ip)?'服务器上已有该 IP 的封禁规则。':''
  return <Dialog title="手动拉黑 IP" icon={<Ban/>} kind="warn" close={close}>
    <form onSubmit={e=>{
      e.preventDefault()
      if(!ip||invalid||!f.writable)return
      close()
      f.block(ip,0)
    }}>
      <div className="form-body">
        <span className="monitor-host" title={f.data?.session}>{f.data?.session}</span>
        <label>来源 IP<input data-initial value={input} onChange={e=>setInput(e.target.value)} spellCheck={false}
          placeholder="单个 IPv4 或 IPv6 地址" autoComplete="off"/></label>
        <p className="hint">{scope}成功后将记入本机封禁库。</p>
        {accepted.has(ip)&&<p className="history-notice">该 IP 有成功登录记录，请确认不会影响正常用户。</p>}
        {invalid&&<p className="error">{invalid}</p>}
      </div>
      <footer><button type="button" className="secondary" onClick={close}>取消</button>
        <button type="submit" className="danger" disabled={!ip||!!invalid||!f.writable}>确认拉黑</button></footer>
    </form>
  </Dialog>
}

const pageSize=100
export function FirewallPanel({firewall:f,attempts}:{firewall:Firewall;attempts:LoginHistory['attempts']}){
  const [server,setServer]=useState(false)
  const [adding,setAdding]=useState(false)
  const [query,setQuery]=useState('')
  const [page,setPage]=useState(0)
  const data=f.data
  if(!data)return <Feedback firewall={f}/>
  const search=query.trim().toLowerCase()
  const accepted=new Set(attempts.filter(a=>a.result==='accepted').map(a=>a.source))
  const missing=f.local.map(r=>r.source).filter(f.blockCandidate)
  const saved=new Set(f.local.map(r=>r.source))
  const matches=(server?f.rules:f.local).filter(r=>r.source.includes(search))
  const pages=Math.ceil(matches.length/pageSize)
  const current=Math.max(0,Math.min(page,pages-1))
  const rows=matches.slice(current*pageSize,(current+1)*pageSize)
  const raw=data.lines??[]
  return <>
    <div className="history-origin ufw-origin">
      <span className="monitor-host" title={data.session}>{data.session}</span>
      <small className={data.active?'ufw-ok':'ufw-warn'}>UFW {data.active?'已启用':'不可用'}</small>
      <button className="block-ip" disabled={!f.writable} onClick={()=>setAdding(true)}><Plus/>手动拉黑</button>
    </div>
    <div className="login-tools ufw-tools">
      <div className="segment" role="group" aria-label="封禁列表">
        {['本机封禁库','当前服务器'].map((label,i)=><button key={label} aria-pressed={server===!!i} disabled={f.writing}
          onClick={()=>{setServer(!!i);setPage(0);setQuery('')}}>{label} {i?f.rules.length:f.local.length}</button>)}
      </div>
      <label><Search/><input type="search" aria-label="搜索 IP" placeholder="搜索 IP" value={query}
        spellCheck={false} autoComplete="off" onChange={e=>{setQuery(e.target.value);setPage(0)}}/></label>
    </div>
    {server?<small>列出对所有端口生效的单 IP 封禁。仅可解除本工具添加的规则，解封保留本机记录。</small>:<>
      <div className="ufw-actions">
        <button className="secondary" disabled={!!f.busy} onClick={f.importIPs} title="每行一个 IP，合并到本机封禁库"><ArrowDownToLine/>导入 TXT</button>
        <button className="secondary" disabled={!!f.busy||!f.local.length} onClick={f.exportIPs} title="仅导出全部 IP，明文保存"><ArrowUpFromLine/>导出 TXT</button>
        <button className="primary" disabled={!f.writable||!missing.length} onClick={()=>f.sync(missing,accepted)}>
          <ListRestart/>同步到当前服务器{data.active?' ('+missing.length+')':''}
        </button>
      </div>
      <small>本机库加密保存，TXT 每行一个 IP。同步只新增全部端口和协议的入站封禁，跳过当前连接和已有规则。</small>
    </>}
    <Feedback firewall={f}/>
    {f.rules.some(rule=>rule.shadowed)&&<p className="history-notice">部分封禁可能被前面的放行规则覆盖，请核对服务器规则顺序。</p>}
    <div className="report-scroll" key={String(server)+current+':'+search}>
      {server&&raw.length>0&&<details className="boot-section ufw-raw">
        <summary><ChevronRight/>UFW 规则原文<small>{raw.length} 行</small></summary>
        <pre tabIndex={0} dir="ltr">{raw.join('\n')}</pre>
      </details>}
      {rows.length?<table className={'login-table '+(server?'server-rules':'local-ips')} aria-label={server?'服务器单 IP 封禁':'本机封禁库'}>
        <thead><tr><th>来源 IP</th><th>{server?'规则来源':'记录来源'}</th><th>{server?'本机库':'记录时间（北京时间）'}</th>
          <th>{server?'规则状态':'同步状态'}</th><th>{server?'服务器操作':'本机操作'}</th></tr></thead>
        <tbody>{rows.map(row=><tr key={row.source}>
          <td dir="ltr">{row.source}</td>
          {'managed' in row?<><td>{row.managed?'本工具':'外部规则'}</td><td>{saved.has(row.source)?'已记录':'未记录'}</td></>:
            <><td><bdi title={row.origin}>{row.origin}</bdi></td><td dir="ltr">{row.time}</td></>}
          <td><RuleState source={row.source} firewall={f}/></td>
          <td>{'managed' in row?row.managed?<button className="subtle" disabled={!f.writable} onClick={()=>f.unblock(row.source)}>解除封禁</button>:'只读':
            <button className="subtle" disabled={!!f.busy} onClick={()=>f.forget(row.source)}>移除记录</button>}</td>
        </tr>)}</tbody>
      </table>:<p className="empty-note" role="status">{search?'没有匹配的 IP。':server?
        data.active?'未发现单 IP 全端口封禁。':'暂时无法读取服务器封禁。':'本机封禁库为空。可导入 TXT，或在「SSH 登录」中拉黑可疑来源。'}</p>}
    </div>
    {pages>1&&<div className="ufw-pages">
      <button className="subtle" disabled={!current} onClick={()=>setPage(current-1)}>上一页</button>
      {current+1} / {pages}
      <button className="subtle" disabled={current===pages-1} onClick={()=>setPage(current+1)}>下一页</button>
    </div>}
    {adding&&<AddIP firewall={f} accepted={accepted} close={()=>setAdding(false)}/>}
  </>
}
