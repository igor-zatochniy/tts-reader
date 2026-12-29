const test=require("node:test");
const assert=require("node:assert/strict");
const {mergeSettings,equalValues}=require("./assets/settings.js");

const mark=(byte,extra)=>({key:"book",byte,label:"at "+byte,...extra});
const base={theme:"light",sort:"recent",marks:[mark(2),mark(1)],favorites:["a","b"],finished:[],recent:["a","b","c"],
  profiles:{a:{title:"A",rate:0},b:{title:"B"}}};
const change=fields=>({...structuredClone(base),...fields});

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
