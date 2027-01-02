const test=require("node:test");
const assert=require("node:assert/strict");
const {mergeSettings,equalValues,changeBookmark,bookChanges}=require("./assets/settings.js");

const mark=(byte,extra)=>({key:"book",byte,label:"at "+byte,...extra});
const base={theme:"light",sort:"recent",marks:[mark(2),mark(1)],favorites:["a","b"],finished:[],recent:["a","b","c"],
  profiles:{a:{title:"A",rate:0},b:{title:"B"}}};
const change=fields=>({...structuredClone(base),...fields});

test("undo restores the exact bookmark removed after a stale write",()=>{
  const fresh=mark(2,{note:"Keep this new note."});
  const saved=[mark(3),fresh,mark(1)];
  const deleted=changeBookmark(saved,{type:"remove",mark:mark(2)});
  assert.deepEqual(deleted.marks,[mark(3),mark(1)]);
  assert.deepEqual(changeBookmark(deleted.marks,deleted.undo).marks,saved);
  assert.deepEqual(changeBookmark(saved,deleted.undo).error,"exists");
});

test("a deleted bookmark needs explicit restoration of the user's draft",()=>{
  const request={type:"edit",mark:mark(2),fields:{note:"draft"}};
  assert.equal(changeBookmark([mark(1)],request).error,"missing");
  const restored=changeBookmark([mark(1)],{...request,type:"add"});
  assert.deepEqual(restored.marks,[mark(2,{note:"draft"}),mark(1)]);
  const updated=changeBookmark([mark(2,{name:"name from disk"})],request);
  assert.deepEqual(updated.marks,[mark(2,{name:"name from disk",note:"draft"})]);
});

test("a stale addition cannot displace the hundredth bookmark or block edits",()=>{
  const initial=Array.from({length:99},(_,i)=>mark(i));
  const saved=changeBookmark(initial,{type:"add",mark:mark(100)}).marks;
  assert.equal(saved.length,100);
  assert.equal(changeBookmark(saved,{type:"add",mark:mark(101)}).error,"limit");
  assert.equal(changeBookmark(saved,{type:"edit",mark:mark(100),fields:{note:"new"}}).marks[0].note,"new");
  assert.equal(initial.length,99);
});

test("editing an imported author's name leaves an unsaved default title alone",()=>{
  const initial={title:"Old title",author:"",design:0,palette:4,key:"book"};
  const changes=bookChanges(initial,{...initial,author:"New author",key:"ignored"});
  assert.deepEqual(changes,{author:"New author"});
  const merged=mergeSettings({profiles:{a:{}}},{profiles:{a:changes}},{profiles:{a:{title:"New title"}}});
  assert.deepEqual(merged.profiles.a,{title:"New title",author:"New author"});
});

test("bookmarks added in both windows survive",()=>{
  const mine=change({marks:[mark(3),...base.marks]}), theirs=change({marks:[mark(4),...base.marks]});
  assert.deepEqual(mergeSettings(base,mine,theirs).marks.map(m=>m.byte),[3,4,2,1]);
});

test("editing a bookmark from another window still counts as a change",()=>{
  const mine=change({sort:"title"}), theirs=change({sort:"title",marks:[mark(3),...base.marks]});
  const merged=mergeSettings(base,mine,theirs);
  assert.ok(equalValues(merged,theirs));
  merged.marks[0].note="Remember the bridge";
  assert.ok(!equalValues(merged,theirs));
});

test("a rename and a note on the same bookmark survive in either order",()=>{
  const rename=change({marks:[mark(2,{name:"Ship",note:""}),mark(1)]});
  const annotate=change({marks:[mark(2,{name:"",note:"Remember the boat"}),mark(1)]});
  const expected=[mark(2,{name:"Ship",note:"Remember the boat"}),mark(1)];
  assert.deepEqual(mergeSettings(base,rename,annotate).marks,expected);
  assert.deepEqual(mergeSettings(base,annotate,rename).marks,expected);
  assert.deepEqual(mergeSettings(change({marks:[]}),rename,annotate).marks,expected);
});

test("clearing a note keeps the other window's updated name",()=>{
  const before=change({marks:[mark(2,{name:"A",note:"old"})]});
  const mine=change({marks:[mark(2,{name:"A",note:""})]});
  const theirs=change({marks:[mark(2,{name:"B",note:"old"})]});
  assert.deepEqual(mergeSettings(before,mine,theirs).marks,[mark(2,{name:"B",note:""})]);
});

test("a change of view keeps everything another window saved",()=>{
  const theirs=change({marks:[mark(9,{note:"new"}),...base.marks],favorites:["c","a","b"],profiles:{...base.profiles,c:{title:"C"}}});
  const merged=mergeSettings(base,change({sort:"title"}),theirs);
  assert.deepEqual(merged,{...theirs,sort:"title"});
});

test("removals and edits apply once, on either side",()=>{
  const mine=change({marks:[mark(1,{note:"mine"})],favorites:["b"]});
  const theirs=change({marks:[mark(2),mark(1),mark(0)],favorites:["a"]});
  const merged=mergeSettings(base,mine,theirs);
  assert.deepEqual(merged.marks,[mark(1,{note:"mine"}),mark(0)]);
  assert.deepEqual(merged.favorites,[]);
});

test("an undone removal returns between its neighbours or in front, never lost",()=>{
  const without=change({marks:[mark(1)]});
  const merged=mergeSettings(without,change({}),without);
  assert.deepEqual(merged.marks.map(m=>m.byte).sort(),[1,2]);
});

test("the book played last here comes first",()=>{
  const merged=mergeSettings(base,change({recent:["c","a","b"]}),change({recent:["b","a","c"]}));
  assert.deepEqual(merged.recent,["c","b","a"]);
});

test("book details merge field by field",()=>{
  const mine=change({profiles:{a:{title:"A",rate:2},b:{title:"B"}}});
  const theirs=change({profiles:{a:{title:"Renamed",rate:0},b:{title:"B",author:"New"}}});
  assert.deepEqual(mergeSettings(base,mine,theirs).profiles,{a:{title:"Renamed",rate:2},b:{title:"B",author:"New"}});
});

test("a book removed in one window stays removed",()=>{
  const without=change({profiles:{a:base.profiles.a}});
  assert.deepEqual(Object.keys(mergeSettings(base,without,change({})).profiles),["a"]);
  assert.deepEqual(Object.keys(mergeSettings(base,change({}),without).profiles),["a"]);
});

test("defaults never replace saved data after a failed first read",()=>{
  const defaults={theme:"light",sort:"recent",marks:[],favorites:[],finished:[],recent:[],profiles:{}};
  const mine={...structuredClone(defaults),recent:["z"],profiles:{z:{listened:5}}};
  const merged=mergeSettings(defaults,mine,change({theme:"dark"}));
  assert.equal(merged.theme,"dark");
  assert.deepEqual(merged.marks,base.marks);
  assert.deepEqual(merged.recent,["z","a","b","c"]);
  assert.deepEqual(merged.profiles,{...base.profiles,z:{listened:5}});
});

test("values compare by content, not key order",()=>{
  assert.ok(equalValues({a:[1,{b:2}],c:null},{c:null,a:[1,{b:2}]}));
  assert.ok(!equalValues({a:undefined},{b:undefined}));
  assert.ok(!equalValues([1,2],[2,1]));
});
