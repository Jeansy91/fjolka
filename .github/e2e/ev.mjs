// node ev.js "<js>" : evaluate in the app's page
const url=(await (await fetch('http://localhost:9222/json')).json()).find(p=>p.type==='page').webSocketDebuggerUrl;
const ws=new WebSocket(url);await new Promise(r=>ws.onopen=r);
ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.id===1){console.log(JSON.stringify(m.result.result?.value??m.result,null,1));process.exit()}};
ws.send(JSON.stringify({id:1,method:'Runtime.evaluate',params:{expression:process.argv[2],awaitPromise:true,returnByValue:true}}));
setTimeout(()=>{console.log('timeout');process.exit(1)},40000);
