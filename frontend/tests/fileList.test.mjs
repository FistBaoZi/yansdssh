// Run with Node 22.18+ via node --test tests/fileList.test.mjs.
import test from 'node:test'
import assert from 'node:assert/strict'
import {fileRows,fullPath,navigate} from '../src/fileList.ts'

const listing={path:'/',entries:[
  {name:'app10.LOG',size:90,modified:100},
  {name:'app2.log',size:1,modified:222},
  {name:'应用',isDir:true,size:4096,modified:210},
  {name:'生成记录.txt',size:10,modified:80}
]}
test('按名称、时间和大小排序不修改源列表',()=>{
  const names=fileRows(listing,'','name').map(x=>x.name)
  assert.equal(names[0],'应用')
  assert.ok(names.indexOf('app2.log')<names.indexOf('app10.LOG'))
  assert.deepEqual(fileRows(listing,'','modified').map(x=>x.modified),[222,210,100,80])
  assert.deepEqual(fileRows(listing,'','size').map(x=>x.size),[90,10,1,4096])
  assert.equal(listing.entries[0].name,'app10.LOG')
})
test('多关键词筛选和同名文件的完整路径',()=>{
  assert.deepEqual(fileRows(listing,' loG   APP2 ','name').map(fullPath),['/app2.log'])
  assert.deepEqual(fileRows(listing,'记录 生','name').map(fullPath),['/生成记录.txt'])
  const found=['/home','/etc'].map(dir=>({dir,name:'App.conf'}))
  assert.deepEqual(fileRows(listing,'conf','name',found).map(fullPath),['/etc/App.conf','/home/App.conf'])
  assert.deepEqual(fileRows(listing,'log','name',[]),[])
})
test('后退前进、刷新和变更路径',()=>{
  const first=navigate({back:[],forward:[]},'','/home')
  const next=navigate(first,'/home','/etc')
  const back=navigate(next,'/etc','/home','back')
  assert.deepEqual(back,{back:[],forward:['/etc']})
  assert.deepEqual(navigate(back,'/home','/etc','forward'),next)
  assert.deepEqual(navigate(back,'/home','/home'),back)
  assert.deepEqual(navigate(back,'/home','/logs'),{back:['/home'],forward:[]})
})
