"use strict";
const test=require("node:test");
const assert=require("node:assert/strict");
const playerKey=require("./assets/keys.js");

const button={tagName:"BUTTON",type:"submit",id:"mark"};
const seek={tagName:"INPUT",type:"range",id:"seek"};
const volume={tagName:"INPUT",type:"range",id:"volume"};

test("keys drive the player when nothing is focused",()=>{
  assert.deepEqual(["Space","ArrowLeft","ArrowRight","KeyB","KeyX"].map(code=>playerKey(code,null,false)),
    ["toggle","rewind","forward","mark",undefined]);
});
test("Space pauses after a button was clicked with the mouse",()=>{
  assert.equal(playerKey("Space",button,true),"toggle");
  assert.equal(playerKey("ArrowRight",button,true),"forward");
});
test("a button reached with Tab keeps its own keys",()=>{
  for(const code of ["Space","ArrowLeft","KeyB"])assert.equal(playerKey(code,button,false),undefined);
});
test("arrows on the book slider move by seconds, not by bytes",()=>{
  for(const byMouse of [true,false]){
    assert.equal(playerKey("ArrowRight",seek,byMouse),"forward");
    assert.equal(playerKey("ArrowUp",seek,byMouse),"forward");
    assert.equal(playerKey("ArrowLeft",seek,byMouse),"rewind");
    assert.equal(playerKey("ArrowDown",seek,byMouse),"rewind");
    assert.equal(playerKey("PageUp",seek,byMouse),undefined);
  }
});
test("the volume slider keeps its arrows and gives up Space",()=>{
  assert.equal(playerKey("Space",volume,true),"toggle");
  assert.equal(playerKey("ArrowLeft",volume,true),undefined);
});
test("typing is never intercepted",()=>{
  for(const target of [{tagName:"INPUT",type:"search",id:"search"},{tagName:"TEXTAREA",type:"textarea"},{tagName:"SELECT",type:"select-one"}])
    for(const code of ["Space","KeyB","ArrowLeft"])assert.equal(playerKey(code,target,true),undefined);
});
