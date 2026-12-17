import type {Profile} from './api'

// Each attempt gets a new transport ID so pending input and transfer callbacks
// from the previous connection cannot land in the new shell.
export const retrySeconds=[3,6,12]
export function nextDelay(enabled:boolean,network:boolean,profileId:string,attempt:number){
  return enabled&&network&&profileId?retrySeconds[attempt]:undefined
}
export type TerminalChange={wire?:string;profile?:Profile;error?:string}
