const test=require("node:test");
const assert=require("node:assert/strict");
const TextMap=require("./assets/navigation.js");

const encode=text=>new TextEncoder().encode(text);
const map=text=>new TextMap(text,encode(text));

test("sentences and paragraphs use UTF-8 byte positions",()=>{
  const first="Їжак 🦔 біжить. ", second="Ще одне речення.\r\n\r\n";
  const text=first+second+"  Розділ 2.\nОстанній абзац.";
  const book=map(text), next=encode(first).length, paragraph=encode(first+second+"  ").length;
  assert.equal(book.sentence(0,1),next);
  assert.equal(book.sentence(next+4),next);
  assert.equal(book.sentence(next,-1),0);
  assert.equal(book.paragraph(next,1),paragraph);
  assert.equal(book.paragraph(paragraph,-1),0);
  assert.equal(book.paragraph(text.indexOf("Ї"),-1),0);
  assert.match(book.excerpt(paragraph),/^Розділ 2/);
  assert.equal(book.sentences(0,book.bytes.length).map(s=>s.segment).join(""),text);
});

test("timeline stays monotone across block boundaries and scripts",()=>{
  for(const count of [1,31,32,33,64,65,129]){
    const book=map(Array.from({length:count},(_,i)=>i%3?"sky":"українська").join(" "));
    assert.equal(book.fraction(0),0);
    assert.equal(book.fraction(book.bytes.length),1);
    let previous=0;
    for(let i=0;i<=1000;i++){
      const pos=book.at(i/1000);
      assert.ok(pos>=previous&&pos<book.bytes.length);
      assert.notEqual(book.bytes[pos]&192,128);
      previous=pos;
    }
  }
});

test("equal word counts get equal time even with different byte lengths",()=>{
  const a="набережна ".repeat(32),b="a ".repeat(32);
  const book=map(a+b);
  assert.equal(book.fraction(encode(a).length),.5);
  assert.equal(book.at(.5),encode(a).length);
  assert.equal(book.at(-1),0);
  assert.ok(book.at(2)<book.bytes.length);
});

test("a long word never cuts a multibyte character or a surrogate pair",()=>{
  const book=map("📚".repeat(5000));
  assert.equal(book.boundary(3),0);
  assert.equal(book.word(701),700);
  assert.equal(book.excerpt(0,3),"📚📚📚…");
});
