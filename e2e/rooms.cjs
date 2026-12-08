const { freePort: port, launchBrowser } = require("./preview.cjs");
const fs=require('node:fs'),path=require('node:path'),http=require('node:http'),crypto=require('node:crypto');
const {spawn,execFileSync}=require('node:child_process'),assert=require('node:assert/strict');
const binary=path.resolve(process.argv[2]||'bin/aicat-e2e'),root=path.resolve(process.argv[3]||'build/rooms-'+Date.now());
if(fs.existsSync(root))throw Error('Use a fresh output directory');
fs.mkdirSync(root,{recursive:true,mode:0o700});const home=path.join(root,'home');fs.mkdirSync(home,{mode:0o700});
const report={passed:false,checks:[],command:process.argv,binarySHA256:crypto.createHash('sha256').update(fs.readFileSync(binary)).digest('hex'),coverage:'Real Bun NPM installation, stdio channel protocol, Room storage/dispatch, authenticated HTTP MCP and headless UI. Channel, Codex and ACP agents are protocol fixtures; no native UI or live delivery.'};
const pause=ms=>new Promise(r=>setTimeout(r,ms));
async function wait(fn,timeout=25000){let last;for(const end=Date.now()+timeout;Date.now()<end;){try{const value=await fn();if(value)return value;}catch(e){last=e;}await pause(70);}throw Error('timeout '+(last?.stack||fn));}
const check=(name,condition=true)=>{assert(condition,name);report.checks.push(name);console.log('PASS',name);};
const rows=file=>fs.existsSync(file)?fs.readFileSync(file,'utf8').split('\n').filter(Boolean).map(JSON.parse):[];
const hash=s=>crypto.createHash('sha256').update(s).digest('hex');
let cliFixture;
let proc,browser,server,preview,token,base,log,registry,page;
async function rpc(method,...args){const r=await fetch(new URL('/rpc',preview),{method:'POST',headers:{'Content-Type':'application/json','X-Aicat-Preview':token},body:JSON.stringify({method:'Desktop.'+method,args})});const v=await r.json();if(!r.ok)throw Error(JSON.stringify(v));return v;}
async function start(){const f=path.join(root,'preview-url');fs.rmSync(f,{force:true});proc=spawn(binary,['--home',home],{env:{...(cliFixture?.env ?? process.env),AICAT_E2E_BACKGROUND:'1',AICAT_E2E_OS_STATE:path.join(root,'os-state.json'),AICAT_E2E_PREVIEW:f},stdio:['ignore',log,log]});preview=await wait(()=>fs.existsSync(f)&&fs.readFileSync(f,'utf8').trim());token=new URL(preview).searchParams.get('token');await wait(async()=> (await rpc('State')).gateway.state==='ready');}
async function stop(){if(proc?.exitCode===null){proc.kill('SIGTERM');await wait(()=>proc.exitCode!==null);assert.equal(proc.exitCode,0);}}
const channel='fixture.room-channel';
const groupRoom='S:account-a_group';
async function emit(room,id,text=id,extra={}){return rpc('ReadExtensionData',channel,{message:{msgid:id,roomid:room,from:'peer',msgtype:'text',msgtime:Date.now(),text:{content:text},...extra}});}
async function list(){return rpc('ListRooms');}
async function room(conversation){const r=(await list()).find(x=>x.channel===channel&&x.conversation===conversation);assert(r,'missing '+conversation);return rpc('ReadRoomByID',r.id);}
async function configure(conversation,patch){const r=await room(conversation);await rpc('UpdateRoomSettings',r.id,{...r.settings,...patch});return r.id;}
async function messages(conversation){return rows(path.join(home,'rooms',(await room(conversation)).id,'context/messages.log'));}
async function tasks(conversation){const r=await room(conversation);return (await rpc('State')).messageChannels[channel].tasks.filter(t=>t.room===conversation&&t.source===r.source);}
async function completed(conversation,id,status='completed'){return (await tasks(conversation)).some(t=>t.trigger.msgid===id&&t.status===status);}
async function tool(name,args,auth=true,headers={}){const r=await fetch(base+'/mcp',{method:'POST',headers:{'Content-Type':'application/json','Accept':'application/json, text/event-stream',...headers,...(auth?{Authorization:'Bearer '+fs.readFileSync(path.join(home,'mcp-token'),'utf8').trim()}: {})},body:JSON.stringify({jsonrpc:'2.0',id:'fixture',method:'tools/call',params:{name,arguments:args}})});if(r.status!==200)return {httpStatus:r.status};return r.json();}
const sendArgs=(target,text)=>({target_room_id:target,text});
const receipt=r=>r.result?.structuredContent||JSON.parse(r.result.content[0].text);
function channelSends() {
  const dir = path.join(home,'state',channel);
  return fs.readdirSync(dir).filter(x=>/^[a-f0-9]{64}$/.test(x)).flatMap(x=>rows(path.join(dir,x,'sent.jsonl')));
}

async function checkRoomAgents() {
 const name = 'acp-room';
 await emit(name, 'acp-seed');
 const id = await configure(name, {automatic:true,agent:'codex',model:'room-b'});
 await emit(name,'acp-old-codex');
 await wait(()=>completed(name,'acp-old-codex'));
 browser ??= await launchBrowser();
 page = await browser.newPage({viewport:{width:1280,height:1000}});
 await page.goto(preview);
 await page.waitForFunction(() => !!window.desktop?.state());
 await page.locator('#nav-messages').click();
 await page.locator(`[data-room-id="${id}"]`).click();
 await page.locator('#room-drawer-toggle[aria-expanded=false]').click();
 const select = page.locator('#room-agent'), models=page.locator('#room-model');
 assert.deepEqual(await rpc('ListRoomAgents').then(items=>items.map(x=>x.id)),['codex','claude','gemini','dsh']);
 const frames=()=>rows(path.join(root,'acp.jsonl'));
 for(const agent of ['claude','gemini','dsh']) {
   await select.selectOption(agent);
   await models.locator(`option[value="${agent}-model"]`).waitFor({state:'attached'});
   assert.equal(await models.inputValue(),'');
   await models.selectOption(agent+'-model');
   await wait(async()=> (await room(name)).settings.model===agent+'-model');
   const first=agent==='claude'?'acp-first':agent+'-first', next=agent+'-next';
   await emit(name,first);
   await wait(()=>frames().some(f=>f.msg===first));
   await emit(name,next);
   if(agent==='claude') {
     await wait(()=>completed(name,next,'pending'));
     fs.writeFileSync(path.join(root,'acp-release'),'');
   }
   await wait(async()=>await completed(name,first)&&await completed(name,next));
   const sessions=frames().filter(f=>f.agent===agent&&f.room===id);
   assert.deepEqual(sessions.map(f=>f.method),['session/new',agent==='dsh'?'session/resume':'session/load']);
   assert.equal(sessions[0].sessionId,sessions[1].sessionId);
   const sent=channelSends();
   for(const msg of [first,next]) assert.equal(sent.filter(x=>x.data.roomid===name&&x.data.text.content==='ACP reply '+msg).length,1);
   assert(!sent.some(x=>x.data.text.content==='ACP ordinary output'));
   check(agent+' Room selection, model reset, session continuity and explicit MCP delivery');
 }
 await page.screenshot({path:path.join(root,'room-agents.png'),fullPage:true});
 await page.close();
 page=undefined;
}

async function checkRealRoomAgents() {
  for (const agent of ['claude','gemini','dsh']) {
    const name = 'real-' + agent;
    await emit(name, 'seed-' + agent);
    const id = await configure(name,{automatic:true,agent,model:''});
    const models = await rpc('ListRoomModels',id);
    check(agent + ' real CLI exposes model choices', models.length > 0);
    let session;
    for (const turn of ['one','two']) {
      const msg = name + '-' + turn;
      await emit(name,msg);
      const task = await wait(async () => (await tasks(name)).find(t=>t.trigger.msgid===msg&&['completed','failed','unknown'].includes(t.status)),100000);
      assert.equal(task.status,'completed',task.error);
      const record = JSON.parse(fs.readFileSync(path.join(home,'rooms',id,'room.json'),'utf8'));
      assert.equal(record.runtime.agent,agent);
      assert(record.runtime.threadId);
      session ??= record.runtime.threadId;
      assert.equal(record.runtime.threadId,session);
      const sent = channelSends().filter(x => x.data.roomid===name && x.data.text.content==='Real CLI '+msg);
      check(agent+' real CLI delivers reply '+turn+' through Room MCP',sent.length===1);
    }
  }
}

(async()=>{try{
 const p=await port();base='http://127.0.0.1:'+p;
 const fake=path.join(root,'codex-room-agent.cjs');fs.copyFileSync('e2e/fixtures/codex-room-agent.cjs',fake);
 const codex=path.join(root,'codex');const q=s=>"'"+s.replaceAll("'","'\\''")+"'";fs.writeFileSync(codex,'#!/bin/sh\nexec '+q(process.execPath)+' '+q(fake)+' "$@"\n',{mode:0o700});
 if(process.argv[4]==='agents-cli') {
   cliFixture=await require('./fixtures/room-agent-model.cjs').startRoomAgentModel(root);
   report.coverage='Real local Claude ACP bridge, Gemini CLI and dsh, two Room turns per CLI, isolated credentials, loopback model responses and authenticated MCP delivery to a fixture channel.';
 }
 const acpAgents = cliFixture ? undefined : Object.fromEntries(['claude','gemini','dsh'].map(id => [id, {command:process.execPath,args:[path.resolve('e2e/fixtures/acp-room-agent.cjs'),root,id]}]));
 fs.writeFileSync(path.join(home,'aicat.yaml'),JSON.stringify({ui:{language:'zh-Hans',theme:'light'},gateway:{addr:'127.0.0.1:'+p},systemProxy:{enabled:false},extensions:{traffic:{enabled:false}},messageExecution:{codexBinary:codex,acpAgents,triggerMaxAge:'15m'},roomDefaults:{automatic:false},rooms:{[hash('legacy YAML Room')]:{prompt:'legacy YAML prompt'}}}));
 fs.writeFileSync(path.join(root,'os-state.json'),JSON.stringify({services:[],trusted:true,recordProxyWrites:true}));
 const archives={};
 for(const [name,api] of [['room-channel',3],['bad-channel',1],['bad-entry',3],['bad-template',3],['bad-field',3],['bad-status',3]]){
  const dir=path.join(root,name,'package');fs.mkdirSync(dir,{recursive:true});
  fs.writeFileSync(path.join(dir,'package.json'),JSON.stringify({name:'@fixture/'+name,version:'1.0.0',type:'module',scripts:{postinstall:"touch INSTALL_SCRIPT_RAN"},aicat:{api,id:'fixture.'+name,entry:name==='bad-entry'?'../index.mjs':'index.mjs',identityFields:['account'],selfField:'account',fields:[{key:'account',type:'string',required:true,label:'账号'},...(name==='bad-field'?[{key:'a.b',type:'string'}]:[])],statusMessages:name==='bad-status'?{en:{INVALID:'x'.repeat(1025)}}:undefined,capabilities:{send:true},room:{automatic:name==='bad-template',trigger:{chat:{enabled:true},regex:{enabled:true,pattern:'.*'}}}}}));
  fs.writeFileSync(path.join(dir,'index.mjs'),`import fs from 'node:fs';import path from 'node:path';export function createChannel(api){return {open(){return {opened:true}},close(){},async observe(event){if(event.query?.defaults)await api.updateDefaults(event.query.defaults);if(event.query?.presentation)await api.updateRoom(event.query.presentation);if(event.query?.presentations)await api.updateRooms(event.query.presentations);if(event.query?.input)await api.publish(event.query.input);if(event.query?.message)await api.publish([event.query.message]);return {account:api.configuration.account}},send(event){fs.appendFileSync(path.join(api.stateDirectory,'sent.jsonl'),JSON.stringify(event)+'\\n');if(event.data.text.content.includes('uncertain'))throw Error('PLATFORM_UNCERTAIN');return {confirmation:'fixture_platform',chatId:event.data.roomid}}}}`);
  const tgz=path.join(root,name+'.tgz');execFileSync('tar',['-czf',tgz,'-C',path.dirname(dir),'package']);archives[name]=fs.readFileSync(tgz);
 }
 const versionDir=path.join(root,'room-channel-v2','package');fs.mkdirSync(path.dirname(versionDir),{recursive:true});fs.cpSync(path.join(root,'room-channel','package'),versionDir,{recursive:true});const versionManifest=JSON.parse(fs.readFileSync(path.join(versionDir,'package.json')));versionManifest.version='1.0.1';fs.writeFileSync(path.join(versionDir,'package.json'),JSON.stringify(versionManifest));const versionArchive=path.join(root,'room-channel-v2.tgz');execFileSync('tar',['-czf',versionArchive,'-C',path.dirname(versionDir),'package']);archives['room-channel-v2']=fs.readFileSync(versionArchive);
 server=http.createServer((req,res)=>{const name=['bad-channel','bad-entry','bad-template','bad-field','bad-status'].find(n=>req.url.includes(n))||'room-channel';if(req.url.endsWith('.tgz'))return res.end(archives[req.url.includes('room-channel-v2')?'room-channel-v2':name]);const v={name:'@fixture/'+name,'dist-tags':{latest:'1.0.0'},versions:{'1.0.0':{name:'@fixture/'+name,version:'1.0.0',dist:{tarball:registry+'/'+name+'.tgz',shasum:crypto.createHash('sha1').update(archives[name]).digest('hex')}}}};if(name==='room-channel')v.versions['1.0.1']={name:'@fixture/room-channel',version:'1.0.1',dist:{tarball:registry+'/room-channel-v2.tgz',shasum:crypto.createHash('sha1').update(archives['room-channel-v2']).digest('hex')}};res.setHeader('Content-Type','application/json');res.end(JSON.stringify(v));});
 await new Promise(r=>server.listen(0,'127.0.0.1',r));registry='http://127.0.0.1:'+server.address().port;
 log=fs.openSync(path.join(root,'app.log'),'a');await start();
 const descriptor=name=>({id:'fixture.'+name,name,package:'@fixture/'+name,version:'1.0.0',format:'aicat',registry,publisher:'fixture',summary:'协议夹具'});
 await assert.rejects(rpc('InstallChannelPackage',descriptor('bad-channel')));
 check('unsupported channel API is rejected during actual NPM installation',!fs.existsSync(path.join(home,'extensions/fixture.bad-channel/current.json')));
 for(const name of ['bad-entry','bad-template','bad-field','bad-status'])await assert.rejects(rpc('InstallChannelPackage',descriptor(name)));
 await assert.rejects(rpc('InstallChannelPackage',{...descriptor('version-tag'),version:'latest'}));
 check('installation rejects escaping entry points, self-authorized templates, execution settings in channel fields and non-fixed versions');
 await rpc('InstallChannelPackage',descriptor('room-channel'));
 check('third-party NPM channel installs without rebuilding host and installation scripts stay disabled',!fs.existsSync(path.join(home,'extensions',channel,'1.0.0/node_modules/@fixture/room-channel/INSTALL_SCRIPT_RAN')));
 await rpc('ConfigureMessageChannel',channel,{accountId:'',secret:'',values:{account:'account-a'}});await rpc('SetExtensionEnabled',channel,true);await wait(async()=> (await rpc('State')).messageChannels[channel].phase==='connected');
 await assert.rejects(rpc('ReadExtensionData',channel,{input:{msgid:'invalid-single',roomid:'chat-a',msgtype:'text'}}),/INVALID_CHANNEL_BATCH/);
 await emit('chat-a','seed-a');await emit(groupRoom,'seed-b');const a=await room('chat-a'),b=await room(groupRoom);assert.notEqual(a.id,b.id);
 check('channels submit through installed package and Room acknowledgement while automatic processing is off',(await messages('chat-a')).length===1&&(await tasks('chat-a')).length===0&&(await tasks(groupRoom)).length===0);
 if(cliFixture) {await checkRealRoomAgents();report.passed=true;return;}
 if(process.argv[4]==='agents') {await checkRoomAgents();report.passed=true;return;}
 const updatePresentations = presentations => rpc('ReadExtensionData',channel,{presentations});
 const invalidAvatar = 'http://fixture.invalid/avatar.png';
 await assert.rejects(updatePresentations([
   {roomid:'chat-a',name:'must not apply'},
   {roomid:'presentation-only',avatar:invalidAvatar},
 ]));
 assert.equal((await room('chat-a')).presentation.name, a.presentation.name);
 await assert.rejects(rpc('ReadExtensionData',channel,{
   presentation:{roomid:groupRoom,name:'stale name',avatar:invalidAvatar},
 }));
 const pendingFile = path.join(home,'state',channel,'unconfirmed.json');
 assert.equal(Object.keys(JSON.parse(fs.readFileSync(pendingFile,'utf8'))).length,2);
 await rpc('ReadExtensionData',channel,{presentation:{roomid:groupRoom,name:'Room B'}});
 assert.equal(Object.keys(JSON.parse(fs.readFileSync(pendingFile,'utf8'))).length,1);
 await updatePresentations([
   {roomid:'chat-a',name:'Room A'},
   {roomid:groupRoom,name:'Room B'},
   {roomid:'presentation-only',name:'Metadata without messages'},
 ]);
 assert.equal(Object.keys(JSON.parse(fs.readFileSync(pendingFile,'utf8'))).length,0);
 assert.equal((await room('chat-a')).presentation.name,'Room A');
 assert.equal((await room(groupRoom)).presentation.name,'Room B');
 assert.equal((await room('chat-a')).updatedAt,a.updatedAt);
 assert.equal((await messages('chat-a')).length,1);
 assert.equal((await tasks('chat-a')).length,0);
 assert(!(await list()).some(item => item.conversation === 'presentation-only'));
 check('single and batched presentation updates replace rejected older snapshots without creating messages or Rooms');

 const historyRoom = 'long-history';
 const historyBatch = Array.from({length:3}, (_, i) => ({
   msgid:'history-'+i, roomid:historyRoom, from:'peer', msgtype:'text', historical:true,
   text:{content:String(i).repeat(9000)},
 }));
 await rpc('ReadExtensionData',channel,{input:historyBatch});
 const historyTail = await rpc('ListRoomMessages',(await room(historyRoom)).id,2);
 assert.deepEqual(historyTail.map(item => [item.msgid,item.text.content]),
   historyBatch.slice(-2).map(item => [item.msgid,item.text.content]));
 assert.equal((await tasks(historyRoom)).length,0);
 check('large historical messages read back in order across storage blocks and never dispatch an Agent');
 await configure('chat-a',{automatic:true,model:'room-a',prompt:'ROOM_PROMPT_A',context:{seat:'3'}});await configure(groupRoom,{automatic:true,model:'room-b',prompt:'ROOM_PROMPT_B'});
 assert.deepEqual((await rpc('ListRoomModels',a.id)).map(x=>x.model),['room-a','room-b']);
 const trace=()=>rows(path.join(root,'codex-trace.jsonl'));
 const modelQuery=trace().findLast(event=>event.method==='model/list');
 check('listing Room models lets the Codex process exit normally',trace().some(event=>event.pid===modelQuery.pid&&event.method==='process/exit'&&event.code===0));
 const legacyPayload=Buffer.from('fixture platform payload').toString('base64');
 const channelMetadata={room_type:'direct',local_id:'db-local',server_id:'db-server',sequence:'42',content_type:9,flag:2,tolist:['account-a'],mention_status:'parsed'};
 const messageData={summary:'business summary',context_key:'business-42',mention_ids:['account-a'],sender_remark:'ai.fixture',sender_identity:{authority:'1970325000000000',subject:'fixture'}};
 await emit('chat-a','reply-a','reply-a',{...channelMetadata,...messageData,raw_content:legacyPayload});await emit(groupRoom,'reply-b','reply-b',{room_type:'group'});await wait(async()=> await completed('chat-a','reply-a')&&await completed(groupRoom,'reply-b'));
 let turnA=trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='reply-a'),turnB=trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='reply-b');
 const sent=channelSends;
 const turnInput = frame => JSON.parse(frame.params.input[0].text);
 const inputA = turnInput(turnA), inputB = turnInput(turnB);
 const contexts = (threadID, frames = trace()) => frames
   .filter(frame => frame.method === 'thread/inject_items' && frame.params.threadId === threadID)
   .flatMap(frame => frame.params.items)
   .filter(item => item.role === 'user')
   .map(item => JSON.parse(item.content[0].text).room_context);
 const initialFrames = trace();
 const initFor = room => initialFrames.find(frame => frame.method === 'thread/start' &&
   frame.params.developerInstructions.split('\n')[0] === 'roomid: ' + room.id);
 assert.equal(initFor(a).params.model, 'room-a');
 const groupConfig = initFor(b).params.config;
 assert.equal(initFor(b).params.model, 'room-b');
 assert.equal(groupConfig['mcp_servers.aicat.http_headers.X-Aicat-Room-Kind'], 'group');
 assert(!groupConfig['mcp_servers.aicat.http_headers.X-Aicat-Peer']);
 assert(!groupConfig['mcp_servers.aicat.http_headers.X-Aicat-Peer-Identity']);
 assert.equal(initFor(a).params.config['mcp_servers.aicat.http_headers.X-Aicat-Room-Kind'], 'direct');
 assert.equal(initFor(a).params.config['mcp_servers.aicat.http_headers.X-Aicat-Peer'], 'peer');
 assert.equal(initFor(a).params.config['mcp_servers.aicat.http_headers.X-Aicat-Peer-Identity'], '1970325000000000/fixture');
 const indexA = initialFrames.findIndex(frame => frame.method === 'turn/start' && frame.params.threadId === turnA.params.threadId);
 assert.deepEqual(contexts(turnA.params.threadId, initialFrames.slice(0, indexA)), [{ seat: '3' }]);
 assert.deepEqual(contexts(turnB.params.threadId, initialFrames), []);
 assert.deepEqual(Object.keys(inputA), ['trigger_messages']);
 assert.deepEqual(Object.keys(inputB), ['trigger_messages']);
 check('Room IDs, channel-declared identity and business context reach the thread; turns carry only messages',
   !('dynamicTools' in turnA.params) && trace().some(x => x.method === 'mcp_tool_call' && x.name === 'messages_send'));
 const firstTrigger=inputA.trigger_messages[0],storedTrigger=(await messages('chat-a')).find(m=>m.msgid==='reply-a');
 assert.equal(storedTrigger.roomid, 'chat-a');
 for(const [key,value] of Object.entries(channelMetadata)){assert.deepEqual(storedTrigger[key],value);assert(!Object.hasOwn(firstTrigger,key),key);}
 for(const [key,value] of Object.entries(messageData))assert.deepEqual(firstTrigger[key],value);
 assert.deepEqual(storedTrigger.sender_identity,firstTrigger.sender_identity);
 assert(!Object.hasOwn(inputB.trigger_messages[0],'sender_identity'));
 check('channel sender identity reaches model input and history unchanged; absent identity stays absent');
 assert.deepEqual(firstTrigger.text,{content:'reply-a'});
 assert(!Object.hasOwn(storedTrigger,'raw_content')&&!Object.hasOwn(firstTrigger,'raw_content'));
 check('turn/start receives normalized message content while platform metadata is available in Room history');
 const storedA=JSON.parse(fs.readFileSync(path.join(home,'rooms',a.id,'room.json'),'utf8'));check('Room binding, settings and thread state share room.json',storedA.version===2&&storedA.id===a.id&&storedA.settings.automatic===true&&storedA.runtime.threadId&&!fs.existsSync(path.join(home,'rooms',a.id,'settings.json'))&&!fs.existsSync(path.join(home,'rooms',a.id,'agent.json')));
 const configFile=path.join(home,'aicat.yaml'),globalConfig=JSON.parse(execFileSync(path.join(path.dirname(binary),'channel-host/bun'),['-e','console.log(JSON.stringify(Bun.YAML.parse(await Bun.file(process.argv.at(-1)).text())))',configFile],{encoding:'utf8'}));
 globalConfig.roomDefaults={automatic:false,prompt:'GLOBAL_PROFILE',context:{global:'profile'}};fs.writeFileSync(configFile,JSON.stringify(globalConfig));
 await emit('profile-room','profile-seed');const profileRoom=await room('profile-room');
 await configure('profile-room',{automatic:true,model:'room-a'});
 assert.equal((await room('profile-room')).settings.prompt,'GLOBAL_PROFILE');
 globalConfig.roomDefaults.prompt='GLOBAL_PROFILE_UPDATED';fs.writeFileSync(configFile,JSON.stringify(globalConfig));
 assert.equal((await room('profile-room')).settings.prompt,'GLOBAL_PROFILE_UPDATED');
 const defaults=values=>rpc('ReadExtensionData',channel,{defaults:values});
 const profileCount=(await messages('profile-room')).length,profileTasks=(await tasks('profile-room')).length;
 await defaults({prompt:'CHANNEL_PROFILE_ONE',context:{self_avatar:'https://avatars.fixture.test/one.png'}});
 assert.equal((await room('profile-room')).settings.prompt,'CHANNEL_PROFILE_ONE');
 assert.equal((await room('chat-a')).settings.prompt,'ROOM_PROMPT_A');
 assert.equal((await room('profile-room')).settings.model,'room-a');
 assert.equal((await messages('profile-room')).length,profileCount);assert.equal((await tasks('profile-room')).length,profileTasks);
 await assert.rejects(defaults({automatic:true}));
 await emit('profile-room','profile-first');await wait(()=>completed('profile-room','profile-first'));
 const profileTurn=trace().find(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='profile-first');
 assert(trace().find(frame=>frame.method==='thread/start'&&frame.params.cwd.endsWith(profileRoom.id)).params.developerInstructions.includes('CHANNEL_PROFILE_ONE'));
 check('live global and account defaults inherit into Rooms while explicit Room fields win, without creating messages or tasks');
 fs.writeFileSync(path.join(root,'codex-gates.json'),JSON.stringify(['profile-held']));
 await emit('profile-room','profile-held');await wait(()=>trace().some(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='profile-held'));
 await defaults({prompt:'CHANNEL_PROFILE_TWO',context:{self_avatar:'https://avatars.fixture.test/two.png'}});
 await emit('profile-room','profile-next');await pause(150);
 assert(!trace().some(frame=>frame.method==='turn/steer'&&frame.params.input[0].text.includes('profile-next')));
 fs.writeFileSync(path.join(root,'codex-gates.json'),'[]');await wait(async()=>await completed('profile-room','profile-held')&&await completed('profile-room','profile-next'));
 const nextProfileTurn=trace().find(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='profile-next');
 assert.equal(nextProfileTurn.params.threadId,profileTurn.params.threadId);
 const profileDeveloper=trace().filter(frame=>frame.method==='thread/inject_items'&&frame.params.threadId===profileTurn.params.threadId)
   .flatMap(frame=>frame.params.items).filter(item=>item.role==='developer');
 assert(profileDeveloper.at(-1).content[0].text.includes('CHANNEL_PROFILE_TWO'));
 assert.deepEqual(contexts(profileTurn.params.threadId),[{self_avatar:'https://avatars.fixture.test/one.png'},{self_avatar:'https://avatars.fixture.test/two.png'}]);
 check('account profile changes update the existing thread on its next independent turn and never steer a turn with new settings');
 await defaults({});assert.equal((await room('profile-room')).settings.prompt,'GLOBAL_PROFILE_UPDATED');
 await emit('profile-room','profile-clear');await wait(()=>completed('profile-room','profile-clear'));
 check('clearing dynamic account defaults restores global inheritance and refreshes an existing thread');
 const defaultsFile=path.join(home,'state/channel-defaults',hash(channel+'\0'+a.source)+'.json');
 fs.renameSync(defaultsFile,defaultsFile+'.kept');fs.mkdirSync(defaultsFile);
 await assert.rejects(defaults({prompt:'PROFILE_FAILED_OLD'}));
 fs.rmdirSync(defaultsFile);fs.renameSync(defaultsFile+'.kept',defaultsFile);
 await defaults({prompt:'PROFILE_RECOVERED_NEW'});await pause(2300);
 assert.equal((await room('profile-room')).settings.prompt,'PROFILE_RECOVERED_NEW');
 await defaults({});
 check('a new successful profile snapshot supersedes failed pending updates and cannot revert on retry');
 globalConfig.roomDefaults={automatic:false};fs.writeFileSync(configFile,JSON.stringify(globalConfig));
 fs.writeFileSync(path.join(root,'codex-gates.json'),JSON.stringify(['config-held']));
 await emit('chat-a','config-held');await wait(()=>completed('chat-a','config-held','running'));
 await configure('chat-a',{model:'room-b',prompt:'ROOM_PROMPT_CHANGED'});await emit('chat-a','config-follow');await pause(150);
 assert(!(trace().some(x=>x.method==='turn/steer'&&x.params.input[0].text.includes('config-follow'))));
 fs.writeFileSync(path.join(root,'codex-gates.json'),'[]');await wait(async()=> await completed('chat-a','config-held')&&await completed('chat-a','config-follow'));
 check('configuration changes do not steer the old turn; the subsequent task uses its new model',trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='config-held').params.model==='room-a'&&trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='config-follow').params.model==='room-b');
 await emit('model-room','model-seed');
 await configure('model-room',{automatic:true,model:'room-a',prompt:'MODEL_PROMPT',context:{keep:'value'}});
 const modelRoom = await room('model-room');
 const modelRecord = path.join(home,'rooms',modelRoom.id,'room.json');
 const currentHeaders = {'X-Aicat-Room':modelRoom.id,'X-Aicat-Channel':channel,'X-Aicat-Scope':modelRoom.source};
 const beforeModelErrors = fs.readFileSync(modelRecord,'utf8');
 for (const [args,headers] of [
   [{model:'room-b'},{}],
   [{model:'room-b'},{...currentHeaders,'X-Aicat-Scope':'wrong-account'}],
   [{model:'room-b'},{...currentHeaders,'X-Aicat-Channel':'wrong-channel'}],
   [{model:'room-b'},{...currentHeaders,'X-Aicat-Room':'not-a-room'}],
   [{model:'missing-model'},currentHeaders],
   [{model:'Room B'},currentHeaders],
   [{model:''},currentHeaders],
 ]) {
   assert((await tool('rooms_model_set',args,true,headers)).result.isError);
   assert.equal(fs.readFileSync(modelRecord,'utf8'),beforeModelErrors);
 }
 assert.equal((await tool('rooms_model_set',{model:'room-b'},false,currentHeaders)).httpStatus,401);
 fs.writeFileSync(path.join(root,'codex-models-error'),'fail');
 assert((await tool('rooms_model_set',{model:'room-b'},true,currentHeaders)).result.isError);
 assert.equal(fs.readFileSync(modelRecord,'utf8'),beforeModelErrors);
 fs.unlinkSync(path.join(root,'codex-models-error'));
 check('model switching rejects missing or mismatched Room context, unknown IDs, empty models and backend failures without changing settings');
 fs.writeFileSync(path.join(root,'codex-gates.json'),JSON.stringify(['model-switch-confirmation']));
 await emit('model-room','model-switch','switch-model:room-b');
 await wait(async()=> (await room('model-room')).settings.model==='room-b');
 assert(await completed('model-room','model-switch','running'));
 const duringSwitch = JSON.parse(fs.readFileSync(modelRecord,'utf8'));
 assert.equal(duringSwitch.runtime.model,'room-a');
 assert.deepEqual((await room('model-room')).settings,{...modelRoom.settings,model:'room-b'});
 assert.equal((await room(groupRoom)).settings.model,'room-b');
 await emit('model-room','model-follow');await pause(200);
 assert(!trace().some(frame=>frame.method==='turn/steer'&&frame.params.input[0].text.includes('model-follow')));
 assert(!trace().some(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='model-follow'));
 fs.writeFileSync(path.join(root,'codex-gates.json'),'[]');
 await wait(async()=> await completed('model-room','model-switch')&&await completed('model-room','model-follow'));
 const modelSwitchTurn = trace().find(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='model-switch');
 const modelFollowTurn = trace().find(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='model-follow');
 assert.equal(modelSwitchTurn.params.model,'room-a');
 assert.equal(modelFollowTurn.params.model,'room-b');
 assert.notEqual(modelSwitchTurn.params.threadId,modelFollowTurn.params.threadId);
 assert(sent().some(row=>row.data.text.content==='已切换，下一条消息开始使用 room-b'));
 assert((await messages('model-room')).some(row=>row.msgid==='model-switch'));
 assert.deepEqual(contexts(modelFollowTurn.params.threadId),[{keep:'value'}]);
 await emit('model-room','model-same','switch-model:room-b');await wait(()=>completed('model-room','model-same'));
 await emit('model-room','model-same-follow');await wait(()=>completed('model-room','model-same-follow'));
 assert.equal(trace().find(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='model-same-follow').params.threadId,modelFollowTurn.params.threadId);
 check('Agent discovers models and switches its own Room through MCP; confirmation stays on the old model, next message waits for a new-model thread, and repeating the same switch reuses that thread');
 await emit('chat-a','steer-held','hold-agent');
 await wait(()=>completed('chat-a','steer-held','running'));
 await rpc('ReadExtensionData', channel, { input: [
   { msgid: 'steer-peer', from: 'alice', roomid: 'chat-a', room_type: 'direct', msgtype: 'text', text: { content: 'first in batch' } },
   { msgid: 'steer-follow', from: 'bob', roomid: 'chat-a', msgtype: 'text', text: { content: 'release-agent' }, ...channelMetadata },
 ] });
 await wait(async()=> await completed('chat-a','steer-held')&&await completed('chat-a','steer-peer')&&await completed('chat-a','steer-follow'));
 const steer = turnInput(trace().find(frame => frame.method === 'turn/steer' && frame.params.input[0].text.includes('steer-follow')));
 const modelThread = trace().find(frame => frame.method === 'turn/start' &&
   frame.params.clientUserMessageId === 'config-follow').params.threadId;
 assert.notEqual(modelThread, turnA.params.threadId);
 assert.deepEqual(contexts(turnA.params.threadId), [{ seat: '3' }]);
 assert.deepEqual(contexts(modelThread), [{ seat: '3' }]);
 assert.deepEqual(Object.keys(steer).sort(), Object.keys(inputA).sort());
 assert.deepEqual(steer.trigger_messages.map(message => [message.msgid, message.from]), [['steer-peer', 'alice'], ['steer-follow', 'bob']]);
 for (const message of [firstTrigger, ...steer.trigger_messages]) {
   assert(!Object.hasOwn(message, 'roomid') && !Object.hasOwn(message, 'room_type') && !Object.hasOwn(message, 'trigger_reason'));
 }
 const follow = steer.trigger_messages[1];
 check('a batch steers the Room once with both senders and only normalized messages',follow.text.content==='release-agent'&&Object.keys(channelMetadata).every(key=>!Object.hasOwn(follow,key)));
 await configure('chat-a', { context: { seat: '4' } });
 await emit('chat-a', 'context-update');
 await wait(() => completed('chat-a', 'context-update'));
 await configure('chat-a', { context: {} });
 await emit('chat-a', 'context-clear');
 await wait(() => completed('chat-a', 'context-clear'));
 const updates = trace();
 for (const [id, expected] of [
   ['context-update', [{ seat: '3' }, { seat: '4' }]],
   ['context-clear',  [{ seat: '3' }, { seat: '4' }, {}]],
 ]) {
   const index = updates.findIndex(frame => frame.method === 'turn/start' && frame.params.clientUserMessageId === id);
   assert.equal(updates[index].params.threadId, modelThread);
   assert.deepEqual(contexts(modelThread, updates.slice(0, index)), expected);
 }
 check('new model threads get the effective context once and the same thread receives updates and clears before the turn');
 await configure('chat-a',{model:''});await emit('chat-a','default-model');await wait(()=>completed('chat-a','default-model'));
 check('clearing Room model removes the turn override and creates a default-model thread',!('model' in trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='default-model').params));
 const roomLog=path.join(home,'rooms',a.id,'context/messages.log'),kept=roomLog+'.kept';fs.renameSync(roomLog,kept);fs.mkdirSync(roomLog);
 const beforeFailure=(await rpc('State')).messageChannels[channel].tasks.length;
 await emit('chat-a','write-failed');assert.equal((await rpc('State')).messageChannels[channel].tasks.length,beforeFailure);
 fs.rmdirSync(roomLog);fs.renameSync(kept,roomLog);await emit('chat-a','write-restored');await wait(()=>completed('chat-a','write-restored'));
 check('Room write failure is logged without starting a task or blocking the next publish',
   fs.readFileSync(path.join(home,'logs','aicat.log'),'utf8').includes('msg="room message write failed"') &&
   !(await messages('chat-a')).some(message=>message.msgid==='write-failed'));
 const beforeLegacy=await messages('chat-a');
 const replayData={...storedTrigger,msgid:'legacy-room-record'};
 fs.appendFileSync(roomLog,JSON.stringify({...replayData,raw_content:legacyPayload})+'\n');
 const replayEvent={specversion:'1.0',id:replayData.msgid,source:a.source,type:'org.aicat.message.received.v1',datacontenttype:'application/json'};
 const receive=data=>fetch(base+'/api/messages/receive/'+channel,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({...replayEvent,data})});
 const replay=await receive(replayData);assert.equal(replay.status,200);assert.equal((await replay.json()).status,'duplicate');
 const conflict=await receive({...replayData,text:{content:'changed'}});assert.equal(conflict.status,400);
 const legacyRows=await (await fetch(base+'/api/rooms/'+channel+'/chat-a')).json();
 assert.deepEqual(legacyRows.messages.find(m=>m.msgid===replayData.msgid),replayData);
 check('legacy rows with raw payload deduplicate without replaying tasks and still reject changed content',(await messages('chat-a')).length===beforeLegacy.length+1&&!(await tasks('chat-a')).some(t=>t.trigger.msgid===replayData.msgid));
 const invalidSettings={...(await room('chat-a')).settings,model:'bad\nmodel'};await assert.rejects(rpc('UpdateRoomSettings',a.id,invalidSettings));
 const unknownSettings=await fetch(base+'/api/rooms/'+a.id+'/settings',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({...a.settings,source:'forged'})});assert.equal(unknownSettings.status,400);
 check('invalid Room settings and source mutation are rejected without saving',(await room('chat-a')).settings.model==='');
 check('MCP messages_send invokes the channel sender without writing Agent output into messages.log',sent().some(x=>x.data.text.content==='MCP reply reply-a')&&!(await messages('chat-a')).some(x=>x.self||x.from==='codex'));
 await emit('chat-a','ordinary','ordinary-only');await wait(()=>completed('chat-a','ordinary'));check('ordinary Agent final output creates no formal reply',!sent().some(x=>x.data.text.content==='MCP reply ordinary'));
 const c=(await tasks('chat-a')).length;await emit('chat-a','old','old',{msgtime:Date.now()-1200000});await emit('chat-a','self','self',{self:true});await emit('chat-a','historical','historical',{historical:true});await pause(250);check('records older than the configured trigger window, historical and self records are stored without starting tasks while the self trigger is off',(await tasks('chat-a')).length===c&&(await messages('chat-a')).some(x=>x.msgid==='old')&&(await messages('chat-a')).some(x=>x.msgid==='self'&&x.self));await emit('chat-a','older-in-window','older-in-window',{msgtime:Date.now()-720000});await wait(()=>completed('chat-a','older-in-window'));check('messageExecution.triggerMaxAge widens the window beyond the 10m default',true);
 await configure('chat-a',{trigger:{chat:{enabled:false},regex:{enabled:true,pattern:'.*'},self:{enabled:true,pattern:'^self-run'}}});await emit('chat-a','self-skip','self-skip',{self:true});await emit('chat-a','self-run','self-run',{self:true});await wait(()=>completed('chat-a','self-run'));
 check('self trigger only dispatches matching self messages',!(await tasks('chat-a')).some(t=>t.trigger.msgid==='self-skip')&&sent().some(x=>x.data.text.content==='MCP reply self-run'));
 await emit('chat-a','regex-peer','a matching message',{room_type:'group'});
 await wait(()=>completed('chat-a','regex-peer'));
 await configure('chat-a',{trigger:{chat:{enabled:true},regex:{enabled:false,pattern:''},self:{enabled:false,pattern:''}}});
 const group = { room_type: 'group', mention_status: 'parsed' };
 await emit('chat-a','group-plain','plain',group);
 await emit('chat-a','group-all','@all',{...group,mention_all:true});
 await emit('chat-a','group-me','@account-a',{...group,mention_ids:['account-a']});
 await wait(()=>completed('chat-a','group-me'));
 await emit('chat-a','image-direct','',{room_type:'direct',msgtype:'image',text:undefined,image:{url:'https://example.invalid/a.png'}});
 await wait(()=>completed('chat-a','image-direct'));
 const archiveLink = { title: '归档链接标题', description: '归档摘要', link_url: 'https://example.invalid/doc', image_url: 'https://example.invalid/cover.png' };
 const archiveCard = { corpname: '示例企业', userid: 'zhangsan' };
 const archiveNews = { item: [{ title: '图文一', description: '图文摘要', url: 'https://example.invalid/news/1', picurl: 'https://example.invalid/news/1.png' }] };
 await emit('chat-a','archive-link','',{room_type:'direct',action:'send',msgtype:'link',text:undefined,link:archiveLink});
 await wait(()=>completed('chat-a','archive-link'));
 await emit('chat-a','archive-card','',{room_type:'direct',action:'send',msgtype:'card',text:undefined,card:archiveCard});
 await wait(()=>completed('chat-a','archive-card'));
 await emit('chat-a','archive-news','',{room_type:'direct',action:'send',msgtype:'news',text:undefined,info:archiveNews});
 await wait(()=>completed('chat-a','archive-news'));
 const turnMessages = trace().filter(frame => ['turn/start', 'turn/steer'].includes(frame.method)).flatMap(frame => turnInput(frame).trigger_messages);
 const roomTasks = await tasks('chat-a');
 const ignoredGroup = new Set(['group-all', 'group-plain']);
 const history = await messages('chat-a');
 assert(history.some(message => message.msgid === 'group-all' && !Object.hasOwn(message, 'mention_all')));
 assert(!roomTasks.some(task => ignoredGroup.has(task.trigger.msgid)));
 assert(!turnMessages.some(message => ignoredGroup.has(message.msgid)));
 assert.deepEqual(turnMessages.find(message => message.msgid === 'group-me').mention_ids, ['account-a']);
 assert.equal(turnMessages.find(message => message.msgid === 'image-direct').image.url, 'https://example.invalid/a.png');
 assert(!Object.hasOwn(turnMessages.find(message => message.msgid === 'image-direct'), 'text'));
 for (const [id, msgtype, field, expected] of [
   ['archive-link', 'link', 'link', archiveLink],
   ['archive-card', 'card', 'card', archiveCard],
   ['archive-news', 'news', 'info', archiveNews],
 ]) {
   const stored = history.find(message => message.msgid === id);
   const delivered = turnMessages.find(message => message.msgid === id);
   assert.equal(stored.msgtype, msgtype);
   assert.equal(stored.action, 'send');
   assert.deepEqual(stored[field], expected);
   assert(!Object.hasOwn(stored, 'text'));
   assert.equal(delivered.msgtype, msgtype);
   assert.equal(delivered.action, 'send');
   assert.deepEqual(delivered[field], expected);
   assert(!Object.hasOwn(delivered, 'text'));
 }
 assert(roomTasks.every(task => !Object.hasOwn(task, 'triggerReason')));
 assert(turnMessages.every(message => !Object.hasOwn(message, 'trigger_reason') && !Object.hasOwn(message, 'mention_all')));
 const taskLog = fs.readFileSync(path.join(home,'logs','aicat.log'),'utf8').split('\n').filter(line => /msg="message task (updated|failed)"/.test(line));
 assert(taskLog.some(line => line.includes('message=group-me')));
 assert(taskLog.every(line => !line.includes(' reason=')));
 check('chat dispatches explicit mentions and direct images, ignores legacy @all, and omits trigger reasons from tasks, logs and model input');
 assert.equal((await room('chat-a')).settings.trigger.proactive.enabled, false);
 await configure('chat-a', { trigger: { chat: { enabled: true }, proactive: { enabled: true }, regex: { enabled: false, pattern: '' }, self: { enabled: false, pattern: '' } } });
 await emit('chat-a', 'proactive-quiet', 'ordinary-only', group);
 await wait(() => completed('chat-a', 'proactive-quiet'));
 assert(!sent().some(x => x.data.text.content === 'MCP reply proactive-quiet'));
 await emit('chat-a', 'proactive-reply', 'anyone know this?', group);
 await wait(() => completed('chat-a', 'proactive-reply'));
 assert(sent().some(x => x.data.text.content === 'MCP reply proactive-reply'));
 await emit('chat-a', 'proactive-mention', '@account-a please check', { ...group, mention_ids: ['account-a'] });
 await wait(() => completed('chat-a', 'proactive-mention'));
 await emit('chat-a', 'proactive-hold', 'hold-agent', group);
 await wait(() => completed('chat-a', 'proactive-hold', 'running'));
 await rpc('ReadExtensionData', channel, { input: [
  { msgid: 'proactive-steer-plain', from: 'alice', roomid: 'chat-a', msgtype: 'text', text: { content: 'side chatter' }, ...group },
  { msgid: 'proactive-steer-mention', from: 'bob', roomid: 'chat-a', msgtype: 'text', text: { content: 'release-agent' }, ...group, mention_ids: ['account-a'] },
 ] });
 await wait(async () => await completed('chat-a', 'proactive-hold') && await completed('chat-a', 'proactive-steer-plain') && await completed('chat-a', 'proactive-steer-mention'));
 const proactiveFrames = trace();
 const proactiveTurn = proactiveFrames.find(frame => frame.method === 'turn/start' && frame.params.clientUserMessageId === 'proactive-quiet');
 const proactiveDev = proactiveFrames.filter(frame => frame.method === 'thread/inject_items' && frame.params.threadId === proactiveTurn.params.threadId)
  .flatMap(frame => frame.params.items).filter(item => item.role === 'developer');
 assert(proactiveDev.at(-1).content[0].text.includes('proactive: true'));
 const proactiveTurnMsgs = proactiveFrames.filter(frame => ['turn/start', 'turn/steer'].includes(frame.method)).flatMap(frame => turnInput(frame).trigger_messages);
 assert.equal(proactiveTurnMsgs.find(m => m.msgid === 'proactive-quiet').proactive, true);
 assert.equal(proactiveTurnMsgs.find(m => m.msgid === 'proactive-reply').proactive, true);
 assert(!Object.hasOwn(proactiveTurnMsgs.find(m => m.msgid === 'proactive-mention'), 'proactive'));
 const proactiveSteer = turnInput(proactiveFrames.find(frame => frame.method === 'turn/steer' && frame.params.input[0].text.includes('proactive-steer-mention')));
 assert.deepEqual(proactiveSteer.trigger_messages.map(m => [m.msgid, Boolean(m.proactive)]), [['proactive-steer-plain', true], ['proactive-steer-mention', false]]);
 const beforeProactiveFilter = (await tasks('chat-a')).length;
 await emit('chat-a', 'proactive-self', 'my own message', { ...group, self: true });
 await emit('chat-a', 'proactive-historical', 'old group message', { ...group, historical: true });
 await pause(200);
 assert.equal((await tasks('chat-a')).length, beforeProactiveFilter);
 await configure('chat-a', { trigger: { chat: { enabled: true }, proactive: { enabled: false }, regex: { enabled: false, pattern: '' }, self: { enabled: false, pattern: '' } } });
 await emit('chat-a', 'proactive-off', 'should not trigger', group);
 await pause(200);
 assert.equal((await tasks('chat-a')).length, beforeProactiveFilter);
 check('proactive mode injects instructions, marks unaddressed group turns and steers as proactive, preserves @ mentions and filters, and stops after disabling');
 await configure('chat-a',{trigger:{chat:{enabled:true},regex:{enabled:true,pattern:'.*'},self:{enabled:false,pattern:''}}});
 const denied=await tool('messages_send',sendArgs('not-a-room','no'));check('unknown target Room is rejected before channel work',denied.result.isError);
 await emit('chat-a','send-linked','send linked');await wait(()=>completed('chat-a','send-linked'));
 const direct=receipt(await tool('messages_send',sendArgs(a.id,'direct reply')));check('messages_send returns channel delivery and passes only the target conversation and text',direct.status==='sent'&&sent().some(x=>x.data.text.content==='direct reply'&&!('reply_to' in x.data)));
 const uncertain=sendArgs(a.id,'uncertain platform');const count=sent().length;const result=receipt(await tool('messages_send',uncertain));check('each send call reaches the channel once, reports an uncertain result and only logs it',result.status==='unknown'&&sent().length===count+1&&!(await messages('chat-a')).some(x=>x.text?.content==='uncertain platform')&&fs.readFileSync(path.join(home,'logs','aicat.log'),'utf8').includes('room message not confirmed'));
 assert.equal((await tool('messages_send',sendArgs(a.id,'no'),false)).httpStatus,401);
 assert((await tool('messages_send',{text:'missing target'})).result.isError);check('MCP authentication and required target are enforced');
 await configure(groupRoom,{model:'bad-model'});await emit(groupRoom,'model-error');await wait(()=>completed(groupRoom,'model-error','failed'));await configure(groupRoom,{model:'rerouted'});await emit(groupRoom,'rerouted');await wait(()=>completed(groupRoom,'rerouted'));check('an unavailable model fails visibly while a Codex model reroute still completes the turn',!sent().some(x=>x.data.text.content==='MCP reply model-error')&&sent().some(x=>x.data.text.content==='MCP reply rerouted'));
 await configure(groupRoom,{model:'room-b',context:{seat:'B'}});await emit(groupRoom,'snap-1','first hand state',{context_key:'hand-one',summary:'第一局状态'});await wait(()=>completed(groupRoom,'snap-1'));await emit(groupRoom,'snap-new-hand','updated hand state',{context_key:'hand-one',summary:'第一局新状态'});await wait(()=>completed(groupRoom,'snap-new-hand'));
  check('replies to business messages reach the channel without internal context keys',sent().some(x=>x.data.text.content==='MCP reply snap-1')&&sent().some(x=>x.data.text.content==='MCP reply snap-new-hand')&&sent().every(x=>!x.data.context_key));
 browser = await launchBrowser();
 page = await browser.newPage({ viewport: { width: 1280, height: 1000 } });
 const errors = [];
 report.pageErrors = errors;
 page.on('pageerror', e => errors.push(e.message));
 await page.goto(preview);
 await page.waitForFunction(() => !!window.desktop?.state());
 await page.locator('#nav-messages').click();
 const drawer = page.locator('#room-settings');
 const settingsDialog = drawer.locator('dialog[open]');
 async function openSettings(id) {
  await page.locator(`[data-room-id="${id}"]`).click();
  await page.locator('#room-drawer-toggle[aria-expanded=false]').click();
  await drawer.waitFor();
 }
 await configure(groupRoom, { prompt: 'UPDATED_ROOM_PROMPT' });
 await openSettings(profileRoom.id);
 await drawer.getByRole('button', { name: /会话上下文/ }).click();
 await page.locator('#room-context').fill('{"draft":"Profile room draft"}');
 await defaults({ prompt: 'PROFILE_UPDATED_DURING_DRAFT' });
 await settingsDialog.getByRole('button', { name: '保存', exact: true }).click();
 await wait(async () => (await room('profile-room')).settings.context.draft === 'Profile room draft');
 assert.equal((await room('profile-room')).settings.prompt, 'PROFILE_UPDATED_DURING_DRAFT');
 await defaults({ prompt: 'PROFILE_AFTER_DRAFT_SAVE' });
 assert.equal((await room('profile-room')).settings.prompt, 'PROFILE_AFTER_DRAFT_SAVE');
 await page.screenshot({ path: path.join(root, 'profile-draft.png'), fullPage: true });
 check('saving an unrelated Room draft preserves the latest inherited profile and does not pin the old prompt', errors.length === 0);
 const before = (await messages('chat-a')).length;
 await defaults({prompt:'PERSISTED_ACCOUNT_PROFILE'});
 const sentBeforeRestart = sent().length;
 const staleConversation = 'stale-v1';
 const staleID = hash(channel + '\0' + a.source + '\0' + staleConversation);
 const staleDir = path.join(home, 'rooms', staleID);
 const oldRecord = {version:1,id:staleID,channel,source:a.source,conversation:staleConversation,createdAt:'2026-11-17T00:00:00Z',settings:{automatic:true,prompt:'archived prompt'},runtime:{threadId:'stale-thread'}};
 const oldLog = '{"msgid":"old"}\n';
 fs.mkdirSync(path.join(staleDir, 'context'), {recursive:true});
 fs.mkdirSync(path.join(staleDir, 'outbound'));
 fs.writeFileSync(path.join(staleDir, 'room.json'), JSON.stringify(oldRecord));
 fs.writeFileSync(path.join(staleDir, 'context', 'messages.log'), oldLog);
 fs.writeFileSync(path.join(staleDir, 'outbound', 'old.json'), '{"status":"unknown"}');
 const detachedID = hash('detached legacy Room');
 const detachedDir = path.join(home, 'rooms', detachedID);
 fs.mkdirSync(detachedDir);
 fs.writeFileSync(path.join(detachedDir, 'settings.json'), '{"mode":"snapshot"}');
 await stop();
 const bRecordPath = path.join(home, 'rooms', b.id, 'room.json');
 const savedB = JSON.parse(fs.readFileSync(bRecordPath, 'utf8'));
 const { threadId, instructionsHash, model } = savedB.runtime;
 savedB.runtime = { threadId, instructionsHash, model };
 fs.writeFileSync(bRecordPath, JSON.stringify(savedB));
 await start();
 await wait(async()=> (await rpc('State')).messageChannels[channel].phase === 'connected');
 const archiveRoot = path.join(home, 'room-archive');
 const archivesFound = () => fs.readdirSync(archiveRoot).map(name => path.join(archiveRoot, name));
 const archiveDirs = archivesFound();
 const storedArchive = archiveDirs.find(dir => fs.existsSync(path.join(dir, staleID)));
 const configArchive = archiveDirs.find(dir => fs.existsSync(path.join(dir, 'room-config.yaml')));
 assert(storedArchive && configArchive);
 const archivedRoom = path.join(storedArchive, staleID);
 assert.deepEqual(JSON.parse(fs.readFileSync(path.join(archivedRoom, 'room.json'), 'utf8')), oldRecord);
 assert.equal(fs.readFileSync(path.join(archivedRoom, 'context', 'messages.log'), 'utf8'), oldLog);
 assert.equal(fs.readFileSync(path.join(archivedRoom, 'outbound', 'old.json'), 'utf8'), '{"status":"unknown"}');
 assert.equal(fs.readFileSync(path.join(storedArchive, detachedID, 'settings.json'), 'utf8'), '{"mode":"snapshot"}');
 assert.match(fs.readFileSync(path.join(configArchive, 'room-config.yaml'), 'utf8'), /legacy YAML prompt/);
 assert.doesNotMatch(fs.readFileSync(path.join(home, 'aicat.yaml'), 'utf8'), /legacy YAML prompt/);
 check('restart archives complete pre-v2 Room directories and old YAML settings without listing them', !fs.existsSync(staleDir) && !fs.existsSync(detachedDir) && !(await list()).some(item => item.id === staleID));
 check('restart restores account defaults without triggering or replacing explicit Room settings',(await room('profile-room')).settings.prompt==='PERSISTED_ACCOUNT_PROFILE');
 check('restart retains v2 Room settings and history, discards tasks, and never resends', (await messages('chat-a')).length === before && (await tasks('chat-a')).length === 0 && (await room(groupRoom)).settings.prompt === 'UPDATED_ROOM_PROMPT' && sent().length === sentBeforeRestart);
 check('MCP-selected model survives restart', (await room('model-room')).settings.model==='room-b');
 const beforeResume = trace().length;
 await emit(groupRoom, 'resume-legacy-context');
 await wait(() => completed(groupRoom, 'resume-legacy-context'));
 await emit(groupRoom, 'resume-follow');
 await wait(() => completed(groupRoom, 'resume-follow'));
 const resumed = trace().slice(beforeResume);
 const resume = resumed.find(frame => frame.method === 'thread/resume' && frame.params.threadId === threadId);
 assert.equal(resume.params.developerInstructions.split('\n')[0], 'roomid: ' + b.id);
 const firstResumedTurn = resumed.findIndex(frame => frame.method === 'turn/start' && frame.params.clientUserMessageId === 'resume-legacy-context');
 assert(firstResumedTurn >= 0);
 const beforeResumedTurn = resumed.slice(0, firstResumedTurn);
 const instructionUpdate = beforeResumedTurn.filter(frame => frame.method === 'thread/inject_items' && frame.params.threadId === threadId)
   .flatMap(frame => frame.params.items).filter(item => item.role === 'developer');
 assert.equal(instructionUpdate.length, 1);
 assert(instructionUpdate[0].content[0].text.includes('UPDATED_ROOM_PROMPT'));
 assert.deepEqual(contexts(threadId, beforeResumedTurn), [{ seat: 'B' }]);
 assert.deepEqual(contexts(threadId, resumed), [{ seat: 'B' }]);
 check('resuming an older Room initializes its configured context once and retains the stable Room ID');
 await emit(staleConversation, 'fresh-v2');
 const freshRoom = await room(staleConversation);
 check('the next message creates a fresh Room at the same stable ID with defaults and fresh history', freshRoom.id === staleID && !freshRoom.settings.automatic && freshRoom.settings.prompt==='PERSISTED_ACCOUNT_PROFILE' && (await messages(staleConversation)).map(row => row.msgid).join() === 'fresh-v2');
 await stop();
 await start();
 await wait(async()=> (await rpc('State')).messageChannels[channel].phase === 'connected');
 check('restarting again keeps the archive and the fresh Room without repeat archiving', archivesFound().length === archiveDirs.length && (await messages(staleConversation)).length === 1 && fs.existsSync(archivedRoom));
 const beforeSecondResume = trace().length;
 await emit(groupRoom, 'resume-saved-context');
 await wait(() => completed(groupRoom, 'resume-saved-context'));
 const secondResume = trace().slice(beforeSecondResume);
 assert(secondResume.some(frame => frame.method === 'thread/resume' && frame.params.threadId === threadId));
 assert.deepEqual(contexts(threadId, secondResume), []);
 check('a resumed thread keeps its saved context without a duplicate user item');
 check('no outbound ledger is written for Room sends',!fs.existsSync(path.join(home,'rooms',a.id,'outbound'))&&!fs.existsSync(path.join(home,'rooms',a.id,'deliveries')));
 await checkRoomAgents();
 await defaults({prompt:'ACCOUNT_A_PROFILE'});
 await rpc('SetExtensionEnabled',channel,false);assert((await tool('messages_send',sendArgs(a.id,'off'))).result.isError);await rpc('UninstallExtension',channel);check('disabled or uninstalled channel rejects sending and retains Room history',(await messages('chat-a')).length===before);
 await rpc('InstallExtension',channel);await rpc('ConfigureMessageChannel',channel,{accountId:'',secret:'',values:{account:'account-b'}});await rpc('SetExtensionEnabled',channel,true);await wait(async()=> (await rpc('State')).messageChannels[channel].phase==='connected');await emit('chat-a','account-b-seed');assert.equal((await room('chat-a')).settings.prompt,'');const isolated=(await list()).filter(x=>x.conversation==='chat-a'&&x.channel===channel);check('same conversation under another account creates isolated Room with safe defaults',isolated.length===2&&isolated.some(x=>x.id!==a.id&&!x.settings.automatic));const old=await tool('messages_send',sendArgs(a.id,'old'));check('old account task cannot send into another account Room',old.result.isError);
 await rpc('SetExtensionEnabled',channel,false);await rpc('InstallChannelPackage',{...descriptor('room-channel'),version:'1.0.1'});
 check('an installed third-party channel updates to a separately versioned NPM package without changing Room history',(await rpc('State')).extensions.find(x=>x.id===channel).installedVersion==='1.0.1'&&rows(path.join(home,'rooms',a.id,'context/messages.log')).length===before);
 report.passed=true;
 }catch(e){report.error=e.stack;if(page){report.failureBody=await page.locator('body').innerText().catch(()=> '');await page.screenshot({path:path.join(root,'failure.png'),fullPage:true}).catch(()=>{});}throw e;}finally{await stop();if(cliFixture)await new Promise(r=>cliFixture.server.close(r));if(browser)await browser.close();if(server)await new Promise(r=>server.close(r));if(log!==undefined)fs.closeSync(log);fs.writeFileSync(path.join(root,'report.json'),JSON.stringify(report,null,2),{mode:0o600});console.log(JSON.stringify({passed:report.passed,checks:report.checks.length,root}));}})().catch(e=>{console.error(e);process.exitCode=1;});
