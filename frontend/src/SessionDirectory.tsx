import { useEffect, useImperativeHandle, useLayoutEffect, useRef, useState, type Ref, type MouseEvent, type ReactNode } from 'react'
import { ArrowLeft, Check, ChevronDown, ChevronRight, ChevronsDownUp, ChevronsUpDown, Copy, Ellipsis, Eye, Folder, FolderClosed, FolderInput, FolderOpen, FolderPlus, KeyRound, Pencil, Plus, Search, Server, SquareTerminal, Star, Trash2, X } from 'lucide-react'
import { api, rt, address, defaults, errorText, type Ask, type Group, type Library, type Notify, type Profile } from './api'
import { Dialog, type Edit } from './Dialogs'

export type DirectoryHandle = {search:()=>void;reveal:(p:Profile)=>void}
type Props = {
  ref:Ref<DirectoryHandle>; library:Library; connect:(p:Profile)=>void; options:(p:Profile)=>void
  viewPassword:(p:Profile)=>void; edit:(edit:Edit)=>void; remove:(p:Profile)=>void; reload:()=>Promise<void>; ask:Ask; notify:Notify
}
type Target = {kind:'blank'}|{kind:'group';group:Group}|{kind:'profile';profile:Profile}
type Popup = {target:Target;x:number;y:number;origin:HTMLElement}
type GroupEdit = {rename?:Group;move?:Profile}
const loose:Group={id:'',name:'未分组'}

export function SessionDirectory({ref,library,connect,options,viewPassword,edit,remove,reload,ask,notify}:Props){
  const [query,setQuery]=useState('')
  const [favoritesOnly,setFavoritesOnly]=useState(false)
  const [selected,setSelected]=useState('')
  const [folded,setFolded]=useState<Set<string>>(new Set())
  const [favoriteFolded,setFavoriteFolded]=useState<Set<string>>(new Set())
  const [searchFolded,setSearchFolded]=useState<Set<string>>(new Set())
  const [menu,setMenu]=useState<Popup>()
  const [groupEdit,setGroupEdit]=useState<GroupEdit>()
  const [scrollTo,setScrollTo]=useState<{group:string;profile?:string}>()
  const list=useRef<HTMLDivElement>(null)
  const search=useRef<HTMLInputElement>(null)
  const activeRow=useRef<HTMLDivElement>(null)
  const {groups,profiles}=library
  const all=[...groups,loose]
  const filter=query.trim().toLowerCase()
  const terms=filter?filter.split(/\s+/):[]
  const byId=new Map(all.map(group=>{
    const name=group.name.toLowerCase()
    return [group.id,{group,remaining:terms.filter(t=>!name.includes(t)),items:[] as Profile[]}]
  }))
  for(const p of profiles){
    if(favoritesOnly&&!p.favorite)continue
    const bucket=byId.get(p.groupId)??byId.get('')!
    if(bucket.remaining.length){
      const details=(p.name+' '+address(p)).toLowerCase()
      if(!bucket.remaining.every(term=>details.includes(term)))continue
    }
    bucket.items.push(p)
  }
  const visible=[...byId.values()].filter(({group,remaining,items})=>items.length||(!favoritesOnly&&!remaining.length&&(group.id||groups.length)))
  const count=visible.reduce((n,b)=>n+b.items.length,0)
  const hidden=filter?searchFolded:favoritesOnly?favoriteFolded:folded
  const setHidden=filter?setSearchFolded:favoritesOnly?setFavoriteFolded:setFolded
  const isOpen=(id:string)=>!hidden.has(id)
  const expanded=visible.some(({group})=>isOpen(group.id))
  const rows=visible.flatMap(b=>isOpen(b.group.id)?b.items:[])
  const selectedIndex=rows.findIndex(p=>p.id===selected)
  const currentIndex=selectedIndex<0&&filter&&rows.length?0:selectedIndex
  const current=rows[currentIndex]
  useLayoutEffect(()=>{
    if(document.activeElement===search.current)activeRow.current?.scrollIntoView({block:'nearest'})
  },[current?.id,filter,favoritesOnly])
  function updateQuery(next:string){
    setQuery(next)
    setSelected('')
    setSearchFolded(new Set())
  }
  function showFavorites(only:boolean){
    setFavoritesOnly(only)
    setSearchFolded(new Set())
    setSelected('')
    list.current?.scrollTo(0,0)
  }
  function toggle(id:string){
    setHidden(prev=>{
      const next=new Set(prev)
      if(next.has(id))next.delete(id)
      else next.add(id)
      return next
    })
  }
  function toggleAll(){
    setHidden(expanded?new Set(visible.map(({group})=>group.id)):new Set())
  }
  function reveal(group:string,profile?:string){
    setQuery('')
    setFavoritesOnly(false)
    setFolded(prev=>{const next=new Set(prev);next.delete(group);return next})
    if(profile)setSelected(profile)
    setScrollTo({group,profile})
  }
  useImperativeHandle(ref,()=>({
    search(){search.current?.focus();search.current?.select()},
    reveal(p){reveal(p.groupId,p.id)}
  }))
  useLayoutEffect(()=>{
    if(!scrollTo)return
    const nodes=list.current?.querySelectorAll<HTMLElement>('[data-session],[data-group]')
    const row=Array.from(nodes??[]).find(el=>scrollTo.profile?el.dataset.session===scrollTo.profile:el.dataset.group===scrollTo.group)
    if(row){row.scrollIntoView({block:'nearest'});setScrollTo(undefined)}
  },[scrollTo,library])
  const create=(groupId='')=>edit({mode:'new',profile:{...defaults,groupId}})
  const editProfile=(p:Profile)=>edit({mode:'edit',profile:p})
  function popup(e:MouseEvent<HTMLElement>,target:Target){
    e.stopPropagation()
    e.preventDefault()
    const origin=target.kind==='blank'?search.current!:e.currentTarget.querySelector('button')??e.currentTarget
    const r=e.currentTarget.getBoundingClientRect()
    const pointer=e.type==='contextmenu'&&(e.clientX!==0||e.clientY!==0)
    if(target.kind==='profile')setSelected(target.profile.id)
    setMenu({target,origin,x:pointer?e.clientX:r.left+8,y:pointer?e.clientY:r.bottom})
  }
  async function move(p:Profile,g:Group){
    try{
      await api.MoveProfile(p.id,g.id)
      await reload()
      reveal(g.id,p.id)
      notify('会话已移至“'+g.name+'”')
    }catch(e){notify(errorText(e),true)}
  }
  async function toggleFavorite(p:Profile){
    try{
      await api.SetFavorite(p.id,!p.favorite)
      await reload()
      notify(p.favorite?'已取消收藏':'已收藏会话')
    }catch(e){notify(errorText(e),true)}
  }
  async function deleteGroup(g:Group){
    const n=profiles.filter(p=>p.groupId===g.id).length
    const detail='将删除分组“'+g.name+'”。'+(n?n+' 个会话将移到“未分组”，已保存的凭据会保留。':'')
    if(!await ask({title:'删除分组？',kind:'danger',detail,action:'删除分组'}))return
    try{
      await api.DeleteGroup(g.id)
      await reload()
      if(n)reveal('')
      notify('分组已删除')
    }catch(e){notify(errorText(e),true)}
  }
  async function saveGroup(name:string){
    const {rename,move:profile}=groupEdit!
    if(rename)await api.RenameGroup(rename.id,name)
    const group=rename?{id:rename.id,name}:await api.CreateGroup(name)
    setGroupEdit(undefined)
    await reload()
    reveal(group.id)
    if(profile)await move(profile,group)
  }
  async function copyHost(p:Profile){
    try{
      if(!await rt?.ClipboardSetText(p.host))throw Error()
      notify('已复制主机地址')
    }catch{notify('无法复制主机地址',true)}
  }
  const actions:Action[]=[]
  const target=menu?.target
  if(target?.kind==='profile'){
    const p=target.profile
    actions.push(
      {label:'连接',icon:<SquareTerminal/>,hint:'Enter',run:()=>connect(p)},
      {label:'连接选项…',icon:<KeyRound/>,run:()=>options(p)}
    )
    if(p.saved&&!p.keyPath)actions.push({label:'查看密码',icon:<Eye/>,run:()=>viewPassword(p)})
    actions.push(
      {label:p.favorite?'取消收藏':'收藏会话',icon:<Star className={p.favorite?'favorite-star':''}/>,divider:true,run:()=>toggleFavorite(p)},
      {label:'编辑会话',icon:<Pencil/>,hint:'F2',run:()=>editProfile(p)},
      {label:'移动到分组',icon:<FolderInput/>,children:[
        ...all.map(g=>({label:g.name,icon:<Folder/>,current:g.id===(p.groupId||''),run:()=>move(p,g)})),
        {label:'新建分组…',divider:true,icon:<FolderPlus/>,run:()=>setGroupEdit({move:p})}
      ]},
      {label:'复制主机地址',icon:<Copy/>,run:()=>copyHost(p)},
      {label:'删除会话',icon:<Trash2/>,hint:'Del',divider:true,danger:true,run:()=>remove(p)}
    )
  }else if(target){
    const g=target.kind==='group'?target.group:undefined
    actions.push(
      {label:g?'在此新建会话':'新建会话',icon:<Plus/>,run:()=>create(g?.id)},
      {label:'新建分组',icon:<FolderPlus/>,run:()=>setGroupEdit({})}
    )
    if(g?.id)actions.push(
      {label:'重命名分组',icon:<Pencil/>,divider:true,run:()=>setGroupEdit({rename:g})},
      {label:'删除分组',icon:<Trash2/>,danger:true,run:()=>deleteGroup(g)}
    )
    if(!g&&visible.length)actions.push({label:expanded?'全部折叠':'全部展开',divider:true,icon:expanded?<ChevronsDownUp/>:<ChevronsUpDown/>,run:toggleAll})
  }
  return <>
    <button className="primary create" onClick={()=>create()}><Plus/>新建会话</button>
    <div className="adorn filter">
      <Search/><input ref={search} aria-label="搜索会话或分组" placeholder={favoritesOnly?'搜索已收藏的会话':'搜索会话或分组'} value={query}
        title="用空格分隔关键词，↑↓ 选择会话，Enter 连接" spellCheck={false} autoComplete="off"
        onChange={e=>updateQuery(e.target.value)} onKeyDown={e=>{
          if(e.nativeEvent.isComposing||e.keyCode===229)return
          if(e.key==='Escape'){
            if(query)updateQuery('')
            else if(favoritesOnly)showFavorites(false)
          }
          if((e.key==='ArrowDown'||e.key==='ArrowUp')&&rows.length){
            e.preventDefault()
            const delta=e.key==='ArrowDown'?1:-1
            const next=currentIndex<0?(delta===1?0:rows.length-1):(currentIndex+delta+rows.length)%rows.length
            setSelected(rows[next].id)
          }
          if(e.key==='Enter'&&!e.repeat){
            const choice=current??rows[0]
            if(choice){setSelected(choice.id);connect(choice)}
          }
        }}/>
      {query?<button className="icon" title="清空搜索" onClick={()=>{updateQuery('');search.current?.focus()}}><X/></button>:<kbd>Ctrl K</kbd>}
    </div>
    <div className="directory-title" onContextMenu={e=>popup(e,{kind:'blank'})}>
      {favoritesOnly?'我的收藏':'我的会话'}<span>{count}</span>
      <button className="icon favorites-toggle" title={favoritesOnly?'显示全部会话':'只看收藏'} aria-pressed={favoritesOnly}
        onClick={()=>showFavorites(!favoritesOnly)}><Star/></button>
      <button className="icon" title="新建分组" onClick={()=>setGroupEdit({})}><FolderPlus/></button>
      <button className="icon" title={expanded?'全部折叠':'全部展开'} disabled={!visible.length} onClick={toggleAll}>
        {expanded?<ChevronsDownUp/>:<ChevronsUpDown/>}
      </button>
    </div>
    <div className="profile-list" ref={list} onContextMenu={e=>popup(e,{kind:'blank'})}>
      {visible.map(({group:g,items})=>{
        const open=isOpen(g.id)
        const groupMenu=(e:MouseEvent<HTMLElement>)=>popup(e,{kind:'group',group:g})
        return <div className="session-group" key={g.id}>
          <div className="folder-row" data-group={g.id} onContextMenu={groupMenu}>
            <button className="folder-name" aria-expanded={open} aria-label={g.name+' '+items.length} title={g.name} onClick={()=>toggle(g.id)}
              onKeyDown={e=>{if(e.key==='F2'&&g.id)setGroupEdit({rename:g})}}>
              {open?<ChevronDown/>:<ChevronRight/>}{open?<FolderOpen/>:<Folder/>}
              <b>{g.name}</b><small>{items.length}</small>
            </button>
            <button className="icon row-menu" aria-haspopup="menu" title={g.name+'的分组操作'} onClick={groupMenu}><Ellipsis/></button>
          </div>
          {open&&<div className="folder-children">
            {items.map(p=>{
              const profileMenu=(e:MouseEvent<HTMLElement>)=>popup(e,{kind:'profile',profile:p})
              const chosen=current?.id===p.id
              return <div className={'profile'+(chosen?' chosen':'')} key={p.id} ref={chosen?activeRow:null} data-session={p.id} onContextMenu={profileMenu}>
                <button className="load" title={(p.favorite?'已收藏 · ':'')+p.name+'　'+address(p)+'\n双击连接，右键查看更多操作'} aria-pressed={chosen}
                  onClick={()=>setSelected(p.id)} onDoubleClick={()=>connect(p)}
                  onKeyDown={e=>{
                    if(e.repeat||e.ctrlKey||e.altKey||e.metaKey)return
                    if(e.key==='Enter'){e.preventDefault();setSelected(p.id);connect(p)}
                    if(e.key==='F2')editProfile(p)
                    if(e.key==='Delete')remove(p)
                  }}>
                  {p.favorite?<Star className="favorite-star"/>:<Server/>}<span><b>{p.name}</b><small>{address(p)}</small></span>
                </button>
                <button className="icon row-menu" title={p.name+'的会话操作'} aria-haspopup="menu" onClick={profileMenu}><Ellipsis/></button>
              </div>
            })}
            {!items.length&&<button className="empty-folder" onClick={()=>create(g.id)}><Plus/>新建会话</button>}
          </div>}
        </div>
      })}
      {!visible.length&&<div className="no-profile">{filter?<Search/>:favoritesOnly?<Star/>:<FolderClosed/>}
        <span>{favoritesOnly?(filter?'收藏中没有匹配的会话':'暂无收藏的会话'):filter?'未找到匹配的会话或分组':'暂无保存的会话'}</span>
        {favoritesOnly&&<>
          {!filter&&<small>右键会话，选择「收藏会话」</small>}
          <button className="subtle" onClick={()=>{showFavorites(false);updateQuery('')}}>显示全部会话</button>
        </>}
        {!favoritesOnly&&!filter&&<button className="subtle" onClick={()=>setGroupEdit({})}><FolderPlus/>新建分组</button>}
      </div>}
    </div>
    {menu&&<DirectoryMenu popup={menu} actions={actions} close={()=>setMenu(undefined)}/>}
    {groupEdit&&<GroupDialog edit={groupEdit} save={saveGroup} close={()=>setGroupEdit(undefined)}/>}
  </>
}

type Action={label:string;icon:ReactNode;hint?:string;danger?:boolean;divider?:boolean;current?:boolean;run?:()=>void;children?:Action[]}
function DirectoryMenu({popup,actions,close}:{popup:Popup;actions:Action[];close:()=>void}){
  const root=useRef<HTMLDivElement>(null)
  const [nested,setNested]=useState(false)
  const sub=actions.find(a=>a.children)
  const entries:Action[]=nested&&sub?.children?[{label:'返回',icon:<ArrowLeft/>},...sub.children]:actions
  const dismiss=(restore=false)=>{close();if(restore)popup.origin.focus({preventScroll:true})}
  useLayoutEffect(()=>{
    const el=root.current!
    el.style.left=Math.max(6,Math.min(popup.x,window.innerWidth-el.offsetWidth-6))+'px'
    el.style.top=Math.max(6,Math.min(popup.y,window.innerHeight-el.offsetHeight-6))+'px'
    el.scrollTop=0
    el.querySelector('button')?.focus({preventScroll:true})
  },[popup,nested])
  useEffect(()=>{
    const exit=()=>close()
    const outside=(e:Event)=>{if(!root.current?.contains(e.target as Node))exit()}
    window.addEventListener('pointerdown',outside,true)
    window.addEventListener('focusin',outside,true)
    window.addEventListener('scroll',outside,true)
    window.addEventListener('blur',exit)
    window.addEventListener('resize',exit)
    return ()=>{
      window.removeEventListener('pointerdown',outside,true)
      window.removeEventListener('focusin',outside,true)
      window.removeEventListener('scroll',outside,true)
      window.removeEventListener('blur',exit)
      window.removeEventListener('resize',exit)
    }
  },[close])
  return <div role="menu" aria-label={nested?'移动到分组':'目录操作'} className="directory-menu" ref={root}
    onContextMenu={e=>e.preventDefault()} onKeyDown={e=>{
      const buttons=[...root.current!.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')]
      const index=buttons.indexOf(document.activeElement as HTMLButtonElement)
      if(e.key==='Escape'||e.key==='Tab'){e.preventDefault();dismiss(true)}
      if(e.key==='ArrowLeft'&&nested)setNested(false)
      if(e.key==='ArrowRight'&&!nested&&actions[index]?.children)setNested(true)
      if(e.key==='ArrowDown'||e.key==='ArrowUp'){
        e.preventDefault()
        buttons[(index+(e.key==='ArrowDown'?1:-1)+buttons.length)%buttons.length].focus()
      }
    }}>
    {entries.map((item,i)=><button key={(nested?'sub':'main')+i} role="menuitem" title={item.label}
      className={(item.danger?'destructive ':'')+(item.divider?'separate':'')} disabled={item.current}
      onClick={()=>{
        if(item.children)return setNested(true)
        if(nested&&i===0)return setNested(false)
        dismiss(true)
        item.run?.()
      }}>
      {item.icon}<span>{item.label}</span>{item.children?<ChevronRight/>:item.current?<Check/>:item.hint?<small>{item.hint}</small>:null}
    </button>)}
  </div>
}

function GroupDialog({edit,save,close}:{edit:GroupEdit;save:(name:string)=>Promise<void>;close:()=>void}){
  const [name,setName]=useState(edit.rename?.name??'')
  const [error,setError]=useState('')
  const [busy,setBusy]=useState(false)
  const cancel=()=>{if(!busy)close()}
  return <Dialog title={edit.rename?'重命名分组':'新建分组'} icon={<FolderPlus/>} kind="group-dialog" close={cancel}>
    <form onSubmit={async e=>{
      e.preventDefault()
      if(busy)return
      if(!name.trim())return setError('请输入分组名称')
      setBusy(true)
      try{await save(name.trim())}catch(e){setError(errorText(e));setBusy(false)}
    }}>
      <div className="form-body">
        <label>分组名称<input data-initial value={name} maxLength={64} placeholder="例如 生产环境" autoComplete="off" disabled={busy}
          onFocus={e=>e.target.select()} onChange={e=>{setName(e.target.value);setError('')}}/></label>
        {edit.move&&<p className="hint">创建后将“{edit.move.name}”移入新分组。</p>}
        {error&&<div role="alert" className="error">{error}</div>}
      </div>
      <footer><button className="secondary" type="button" disabled={busy} onClick={cancel}>取消</button>
        <button className="primary" disabled={busy}>{edit.rename?'保存修改':edit.move?'创建并移动':'创建分组'}</button></footer>
    </form>
  </Dialog>
}
