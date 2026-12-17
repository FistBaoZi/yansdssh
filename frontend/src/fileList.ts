import type { Listing, RemoteEntry } from './api'

export type Order='name'|'modified'|'size'
const collator=new Intl.Collator('zh-CN',{numeric:true,sensitivity:'base'})
export const fullPath=(item:RemoteEntry)=>item.dir.replace(/\/$/,'')+'/'+item.name
export function fileRows(listing:Listing,query:string,order:Order,results?:RemoteEntry[]){
  const terms=query.trim().toLowerCase().split(/\s+/).filter(Boolean)
  const matches=results?results.slice():listing.entries.filter(e=>{
    const name=e.name.toLowerCase()
    return terms.every(term=>name.includes(term))
  }).map(e=>({...e,dir:listing.path}))
  return matches.sort((a,b)=>{
    if(order==='modified'&&a.modified!==b.modified)return b.modified-a.modified
    if(a.isDir!==b.isDir)return (a.isDir?-1:1)*(order==='size'?-1:1)
    if(order==='size'&&!a.isDir&&a.size!==b.size)return b.size-a.size
    return collator.compare(a.name,b.name)||collator.compare(a.dir,b.dir)
  })
}

export type History={back:string[];forward:string[]}
export function navigate(h:History,current:string,next:string,direction?:keyof History):History {
  if(!current||current===next)return h
  return direction==='back'
    ?{back:h.back.slice(0,-1),forward:[...h.forward,current]}
    :{back:[...h.back.slice(-49),current],forward:direction==='forward'?h.forward.slice(0,-1):[]}
}
