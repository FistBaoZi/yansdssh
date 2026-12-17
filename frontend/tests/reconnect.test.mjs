import {test} from 'node:test'
import assert from 'node:assert/strict'
import {nextDelay} from '../src/Reconnect.ts'
test('仅网络中断且重连开启、已保存凭据时按退避时间重试三次',()=>{
  assert.deepEqual([0,1,2,3].map(i=>nextDelay(true,true,'saved',i)),[3,6,12,undefined])
  assert.equal(nextDelay(false,true,'saved',0),undefined)
  assert.equal(nextDelay(true,false,'saved',0),undefined)
  assert.equal(nextDelay(true,true,'',0),undefined)
})
