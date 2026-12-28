"use strict";

// Space, the arrows and B drive the player from anywhere on the page. A button
// keeps the focus after a mouse click, so it only owns Space when the reader
// came to it with Tab. "byMouse" says how the focused control was reached.
const playerKeys={Space:"toggle",ArrowLeft:"rewind",ArrowRight:"forward",KeyB:"mark"};
const seekKeys={...playerKeys,ArrowDown:"rewind",ArrowUp:"forward"};
function playerKey(code,target,byMouse){
  if(!target)return playerKeys[code];
  if(target.tagName==="BUTTON")return byMouse?playerKeys[code]:undefined;
  if(target.type!=="range")return undefined;
  // One step of the slider is a few bytes, less than a word in most chapters.
  if(target.id==="seek")return seekKeys[code];
  return code==="Space"?playerKeys.Space:undefined;
}

if(typeof module!=="undefined")module.exports=playerKey;
