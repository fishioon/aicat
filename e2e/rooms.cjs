const { sendFixture } = require("./fixtures/channel-control.cjs");
const { sleep: pause, freePort: port, launchBrowser } = require("./preview.cjs");
const fs=require('node:fs'),path=require('node:path'),http=require('node:http'),crypto=require('node:crypto');
const {execFileSync}=require('node:child_process'),assert=require('node:assert/strict');
const { roomScenario, rows, roomRecord } = require("./fixtures/room.cjs");
const { binary, root, home, report, check, channel, start, stop, rpc, wait,
  emit, list, room, configure, tasks, completed, sent: channelSends } = roomScenario("rooms", {
  coverage: 'Real Bun NPM installation, stdio channel protocol, Room storage/dispatch, authenticated HTTP MCP and headless UI. Channel, Codex and ACP agents are protocol fixtures; no native UI or live delivery.',
});
const hash=s=>crypto.createHash('sha256').update(s).digest('hex');
let cliFixture;
let browser,server,preview,base,registry,page;
const groupRoom='S:account-a_group';
async function messages(conversation){return rows(path.join(home,'rooms',(await room(conversation)).id,'context/messages.log'));}
let mcpSessionId = '';
async function mcpPost(body, auth=true, headers={}){
  return fetch(base+'/mcp',{method:'POST',headers:{'Content-Type':'application/json','Accept':'application/json, text/event-stream',...headers,...(auth?{Authorization:'Bearer '+fs.readFileSync(path.join(home,'mcp-token'),'utf8').trim()}:{})},body:JSON.stringify(body)});
}
async function ensureMcpSession(){
  if(mcpSessionId) return mcpSessionId;
  const r = await mcpPost({jsonrpc:'2.0',id:'init',method:'initialize',params:{protocolVersion:'2025-06-18',capabilities:{},clientInfo:{name:'rooms-e2e',version:'1'}}});
  if(r.status===200) mcpSessionId = r.headers.get('mcp-session-id') || '';
  return mcpSessionId;
}
async function tool(name,args,auth=true,headers={}){
  const call = async (sid) => mcpPost({jsonrpc:'2.0',id:'fixture',method:'tools/call',params:{name,arguments:args}}, auth, {...headers, ...(sid ? {'Mcp-Session-Id': sid} : {})});
  if(!auth){const r=await call('');if(r.status!==200)return {httpStatus:r.status};return r.json();}
  let r = await call(await ensureMcpSession());
  if(r.status===404){mcpSessionId='';r=await call(await ensureMcpSession());}
  if(r.status!==200)return {httpStatus:r.status};
  return r.json();
}
const sendArgs=(target,text)=>({target_room_id:target,text});
const receipt=r=>r.result?.structuredContent||JSON.parse(r.result.content[0].text);
async function checkRoomAgents() {
 const name = 'acp-room';
 await emit(name, 'acp-seed');
 const id = await configure(name, {automatic:true,agent:'codex',model:'fixture/room-b'});
 await emit(name,'acp-old-codex');
 await wait(()=>completed(name,'acp-old-codex'));
 browser ??= await launchBrowser();
 page = await browser.newPage({viewport:{width:1280,height:1000}});
 await page.goto(preview);
 await page.waitForFunction(() => !!window.desktop?.state());
 await page.locator('#nav-messages').click();
 await page.locator(`[data-room-id="${id}"]`).click();
 const fixtureCLI = path.join(root, 'codex');
 fs.renameSync(fixtureCLI, fixtureCLI+'.offline');
 try {
   await page.locator('#room-drawer-toggle[aria-expanded=false]').click();
   await page.locator('#room-codex-settings').click();
   await page.locator('#codex-recheck:enabled').waitFor();
   assert.equal(await page.locator('#codex-path').innerText(),fixtureCLI);
   assert.match(await page.locator('#codex-runtime').innerText(), /codexBinary/);
   assert.equal(await page.locator('#codex-install').count(),0);
 } finally {
   fs.renameSync(fixtureCLI+'.offline',fixtureCLI);
 }
 await page.locator('#history-back').click();
 await page.locator('#room-drawer-toggle').waitFor();
 if(await page.locator('#room-drawer-toggle').getAttribute('aria-expanded')==='false') await page.locator('#room-drawer-toggle').click();
 await page.locator('#room-agent').waitFor();
 await page.locator('#room-codex-settings').waitFor({state:'hidden'});
 check('missing configured Codex links to settings, preserves the override and detects its return');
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
      const record = roomRecord(home, id);
      assert.equal(record.runtime.agent,agent);
      assert(record.runtime.threadId);
      session ??= record.runtime.threadId;
      assert.equal(record.runtime.threadId,session);
      const sent = channelSends().filter(x => x.data.roomid===name && x.data.text.content==='Real CLI '+msg);
      check(agent+' real CLI delivers reply '+turn+' through Room MCP',sent.length===1);
    }
  }
}

const descriptor=name=>({id:'fixture.'+name,name,package:'@fixture/'+name,version:'1.0.0',format:'aicat',registry,publisher:'fixture',summary:'协议夹具'});
const trace=()=>rows(path.join(root,'codex-trace.jsonl'));
const sent=channelSends;
const turnInput = frame => JSON.parse(frame.params.input[0].text);
const defaults=values=>sendFixture(home, channel,{defaults:values});
const contexts = (threadID, frames = trace()) => frames
   .filter(frame => frame.method === 'thread/inject_items' && frame.params.threadId === threadID)
   .flatMap(frame => frame.params.items)
   .filter(item => item.role === 'user')
   .map(item => JSON.parse(item.content[0].text).room_context);

async function installRoomChannel(p) {
 const codex = require("./fixtures/codex-launcher.cjs").installCodex(root);
 if(process.argv[4]==='agents-cli') {
   cliFixture=await require('./fixtures/room-agent-model.cjs').startRoomAgentModel(root);
   report.coverage='Real local Claude ACP bridge, Gemini CLI and dsh, two Room turns per CLI, isolated credentials, loopback model responses and authenticated MCP delivery to a fixture channel.';
 }
 const acpAgents = cliFixture ? undefined : Object.fromEntries(['claude','gemini','dsh'].map(id => [id, {command:process.execPath,args:[path.resolve('e2e/fixtures/acp-room-agent.cjs'),root,id]}]));
 fs.writeFileSync(path.join(home,'aicat.yaml'),JSON.stringify({ui:{language:'zh-Hans',theme:'light'},gateway:{addr:'127.0.0.1:'+p},systemProxy:{enabled:false},extensions:{traffic:{enabled:false}},messageExecution:{codexBinary:codex,acpAgents,triggerMaxAge:'15m'},roomDefaults:{automatic:false,model:'fixture/room-a'}}));
 fs.writeFileSync(path.join(root,'os-state.json'),JSON.stringify({services:[],trusted:true,recordProxyWrites:true}));
 const archives={};
 for(const [name,api] of [['room-channel',3],['bad-channel',1],['bad-entry',3],['bad-template',3],['bad-field',3],['bad-status',3]]){
  const dir=path.join(root,name,'package');fs.mkdirSync(dir,{recursive:true});
  fs.writeFileSync(path.join(dir,'package.json'),JSON.stringify({name:'@fixture/'+name,version:'1.0.0',type:'module',scripts:{postinstall:"touch INSTALL_SCRIPT_RAN"},aicat:{api,id:'fixture.'+name,entry:name==='bad-entry'?'../index.mjs':'index.mjs',identityFields:['account'],selfField:'account',fields:[{key:'account',type:'string',required:true,label:'账号'},...(name==='bad-field'?[{key:'a.b',type:'string'}]:[])],statusMessages:name==='bad-status'?{en:{INVALID:'x'.repeat(1025)}}:undefined,capabilities:{send:true},room:{automatic:name==='bad-template',trigger:{chat:{enabled:true},regex:{enabled:true,pattern:'.*'}}}}}));
  fs.copyFileSync(path.join(__dirname, "fixtures/channel-control.cjs"), path.join(dir, "channel-control.cjs"));
  fs.writeFileSync(path.join(dir,'index.mjs'),`import {fixtureChannel} from './channel-control.cjs';import fs from 'node:fs';import path from 'node:path';export function createChannel(api){return fixtureChannel(api,{open(){return {opened:true}},close(){},async receive(query){if(query?.defaults)await api.updateDefaults(query.defaults);if(query?.presentation)await api.updateRoom(query.presentation);if(query?.presentations)await api.updateRooms(query.presentations);if(query?.input)await api.publish(query.input);if(query?.message)await api.publish([query.message]);return {account:api.configuration.account}},send(event){fs.appendFileSync(path.join(api.stateDirectory,'sent.jsonl'),JSON.stringify(event)+'\\n');if(event.data.text.content.includes('uncertain'))throw Error('PLATFORM_UNCERTAIN');return {confirmation:'fixture_platform',chatId:event.data.roomid}}})}`);
  const tgz=path.join(root,name+'.tgz');execFileSync('tar',['-czf',tgz,'-C',path.dirname(dir),'package']);archives[name]=fs.readFileSync(tgz);
 }
 const versionDir=path.join(root,'room-channel-v2','package');fs.mkdirSync(path.dirname(versionDir),{recursive:true});fs.cpSync(path.join(root,'room-channel','package'),versionDir,{recursive:true});const versionManifest=JSON.parse(fs.readFileSync(path.join(versionDir,'package.json')));versionManifest.version='1.0.1';fs.writeFileSync(path.join(versionDir,'package.json'),JSON.stringify(versionManifest));const versionArchive=path.join(root,'room-channel-v2.tgz');execFileSync('tar',['-czf',versionArchive,'-C',path.dirname(versionDir),'package']);archives['room-channel-v2']=fs.readFileSync(versionArchive);
 server=http.createServer((req,res)=>{const name=['bad-channel','bad-entry','bad-template','bad-field','bad-status'].find(n=>req.url.includes(n))||'room-channel';if(req.url.endsWith('.tgz'))return res.end(archives[req.url.includes('room-channel-v2')?'room-channel-v2':name]);const v={name:'@fixture/'+name,'dist-tags':{latest:'1.0.0'},versions:{'1.0.0':{name:'@fixture/'+name,version:'1.0.0',dist:{tarball:registry+'/'+name+'.tgz',shasum:crypto.createHash('sha1').update(archives[name]).digest('hex')}}}};if(name==='room-channel')v.versions['1.0.1']={name:'@fixture/room-channel',version:'1.0.1',dist:{tarball:registry+'/room-channel-v2.tgz',shasum:crypto.createHash('sha1').update(archives['room-channel-v2']).digest('hex')}};res.setHeader('Content-Type','application/json');res.end(JSON.stringify(v));});
 await new Promise(r=>server.listen(0,'127.0.0.1',r));registry='http://127.0.0.1:'+server.address().port;
 preview = await start(cliFixture?.env);
 await assert.rejects(rpc('InstallChannelPackage',descriptor('bad-channel')));
 check('unsupported channel API is rejected during actual NPM installation',!fs.existsSync(path.join(home,'extensions/fixture.bad-channel/current.json')));
 for(const name of ['bad-entry','bad-template','bad-field','bad-status'])await assert.rejects(rpc('InstallChannelPackage',descriptor(name)));
 await assert.rejects(rpc('InstallChannelPackage',{...descriptor('version-tag'),version:'latest'}));
 check('installation rejects escaping entry points, self-authorized templates, execution settings in channel fields and non-fixed versions');
 await rpc('InstallChannelPackage',descriptor('room-channel'));
 check('third-party NPM channel installs without rebuilding host and installation scripts stay disabled',!fs.existsSync(path.join(home,'extensions',channel,'1.0.0/node_modules/@fixture/room-channel/INSTALL_SCRIPT_RAN')));
 await rpc('ConfigureMessageChannel',channel,{accountId:'',secret:'',values:{account:'account-a'}});await rpc('SetExtensionEnabled',channel,true);await wait(async()=> (await rpc('State')).messageChannels[channel].phase==='connected');
}

async function checkInboundStorage(a, storedTrigger) {
 const roomLog = path.join(home, 'rooms', a.id, 'context/messages.log');
 const kept = roomLog + '.kept';
 fs.renameSync(roomLog, kept);
 fs.mkdirSync(roomLog);
 const beforeFailure=(await rpc('ChannelTasks',channel)).length;
 await emit('chat-a','write-failed');assert.equal((await rpc('ChannelTasks',channel)).length,beforeFailure);
 fs.rmdirSync(roomLog);
 fs.renameSync(kept, roomLog);
 await emit('chat-a', 'write-restored');
 await wait(() => completed('chat-a', 'write-restored'));
 check('Room write failure is logged without starting a task or blocking the next publish',
   fs.readFileSync(path.join(home,'logs','aicat.log'),'utf8').includes('msg="room message write failed"') &&
   !(await messages('chat-a')).some(message=>message.msgid==='write-failed'));
 const beforeReplay=await messages('chat-a');
 const replayData={...storedTrigger,msgid:'replayed-room-record'};
 fs.appendFileSync(roomLog,JSON.stringify(replayData)+'\n');
 const replayEvent={specversion:'1.0',id:replayData.msgid,source:a.source,type:'org.aicat.message.received.v1',datacontenttype:'application/json'};
 const receive=data=>fetch(base+'/api/messages/receive/'+channel,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({...replayEvent,data})});
 const replay=await receive(replayData);assert.equal(replay.status,200);assert.equal((await replay.json()).status,'duplicate');
 const conflict=await receive({...replayData,text:{content:'changed'}});assert.equal(conflict.status,400);
 const replayedRows=await (await fetch(base+'/api/rooms/'+channel+'/chat-a')).json();
 assert.deepEqual(replayedRows.messages.find(m=>m.msgid===replayData.msgid),replayData);
 check('stored messages deduplicate without replaying tasks and still reject changed content',(await messages('chat-a')).length===beforeReplay.length+1&&!(await tasks('chat-a')).some(t=>t.trigger.msgid===replayData.msgid));
 const invalidSettings={model:'bad\nmodel'};await assert.rejects(rpc('UpdateRoomSettings',a.id,invalidSettings));
 const unknownSettings=await fetch(base+'/api/rooms/'+a.id+'/settings',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({...a.settings,source:'forged'})});assert.equal(unknownSettings.status,400);
 check('invalid Room settings and source mutation are rejected without saving',(await room('chat-a')).settings.model==='fixture/room-a');
}

async function checkDispatchRules(a) {
 check('MCP messages_send invokes the channel sender without writing Agent output into messages.log',sent().some(x=>x.data.text.content==='MCP reply reply-a')&&!(await messages('chat-a')).some(x=>x.self||x.from==='codex'));
 const sentToA = () => sent().filter(event => event.data.roomid === 'chat-a');
 async function expectSilent(id, extra = {}) {
   const before = sentToA().length;
   await emit('chat-a', id, 'ordinary-only', extra);
   await wait(() => completed('chat-a', id));
   assert.equal(sentToA().length, before, id + ' should not send any message');
   const record = (await rpc('RecentMessages', channel)).find(r => r.event.data.msgid === id);
   assert.equal(record.taskStatus, 'completed');
 }
 await expectSilent('ordinary');
 check('ordinary Agent output completes the task without a channel send');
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
 await expectSilent('proactive-quiet', group);
 const beforeReply = sentToA().length;
 await emit('chat-a', 'proactive-reply', 'anyone know this?', group);
 await wait(() => completed('chat-a', 'proactive-reply'));
 assert.deepEqual(sentToA().slice(beforeReply).map(x => x.data.text.content), ['MCP reply proactive-reply']);
 await emit('chat-a', 'proactive-mention', '@account-a please check', { ...group, mention_ids: ['account-a'] });
 await wait(() => completed('chat-a', 'proactive-mention'));
 await emit('chat-a', 'proactive-hold', 'hold-agent', group);
 await wait(() => completed('chat-a', 'proactive-hold', 'running'));
 await sendFixture(home, channel, { input: [
  { msgid: 'proactive-steer-plain', from: 'alice', roomid: 'chat-a', msgtype: 'text', text: { content: 'side chatter' }, ...group },
  { msgid: 'proactive-steer-mention', from: 'bob', roomid: 'chat-a', msgtype: 'text', text: { content: 'release-agent' }, ...group, mention_ids: ['account-a'] },
 ] });
 await wait(async () => await completed('chat-a', 'proactive-hold') && await completed('chat-a', 'proactive-steer-plain') && await completed('chat-a', 'proactive-steer-mention'));
 const proactiveFrames = trace();
 const proactiveTurn = proactiveFrames.find(frame => frame.method === 'turn/start' && frame.params.clientUserMessageId === 'proactive-quiet');
 const proactiveDev = proactiveFrames.filter(frame => frame.method === 'thread/inject_items' && frame.params.threadId === proactiveTurn.params.threadId)
  .flatMap(frame => frame.params.items).filter(item => item.role === 'developer');
 const initialPolicy = proactiveFrames.find(frame => frame.method === 'thread/start' && frame.params.cwd.endsWith(a.id) &&
   frame.params.developerInstructions.includes('proactive: true'));
 assert(initialPolicy || proactiveDev.at(-1)?.content[0].text.includes('proactive: true'));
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
}

async function checkDelivery(a) {
 const denied = await tool('messages_send', sendArgs('not-a-room', 'no'));
 check('unknown target Room is rejected before channel work', denied.result.isError);
 await emit('chat-a', 'send-linked', 'send linked');
 await wait(() => completed('chat-a', 'send-linked'));
 const direct = receipt(await tool('messages_send', sendArgs(a.id, 'direct reply')));
 check('messages_send passes the target conversation and text without reply metadata',
   direct.status === 'sent' && sent().some(x => x.data.roomid === 'chat-a' && x.data.text.content === 'direct reply' && !('reply_to' in x.data)));
 const count = sent().length;
 const result = receipt(await tool('messages_send', sendArgs(a.id, 'uncertain platform')));
 assert.equal(result.status, 'unknown');
 assert.equal(sent().length, count + 1);
 assert(!(await messages('chat-a')).some(x => x.text?.content === 'uncertain platform'));
 const records = await rpc('RecentMessages', channel);
 const delivery = records.find(r => r.id === direct.id);
 assert.equal(delivery.status, 'sent');
 assert.equal(delivery.confirmation, 'fixture_platform');
 assert.equal(delivery.taskStatus, undefined);
 assert.equal(records.find(r => r.id === result.id).status, 'unknown');
 const activityLog = fs.readFileSync(path.join(home, 'logs', 'aicat.log'), 'utf8').split('\n');
 check('uncertain delivery is logged once without a retry or Room history entry',
   activityLog.filter(l => l.includes('room message not confirmed') && l.includes('request=' + result.id)).length === 1);
 const binding = 'room_id=' + a.id + ' conversation=chat-a';
 assert(activityLog.some(l => l.includes(binding) && l.includes('message=send-linked')));
 assert(activityLog.some(l => l.includes(binding) && l.includes('request=' + direct.id)));
 check('Agent tasks and delivery receipts use the same Room and conversation identifiers');
 assert.equal((await tool('messages_send',sendArgs(a.id,'no'),false)).httpStatus,401);
 assert((await tool('messages_send',{text:'missing target'})).result.isError);check('MCP authentication and required target are enforced');
}

async function checkRestart(a, b, p, before) {
 await defaults({prompt:'PERSISTED_ACCOUNT_PROFILE'});
 const nextAddress = '127.0.0.1:' + await port();
 await rpc('SetListener', nextAddress);
 assert.equal((await rpc('State')).gateway.addr, '127.0.0.1:' + p);
 await emit('profile-room', 'before-listener-restart');
 await wait(() => completed('profile-room', 'before-listener-restart'));
 assert(sent().some(x => x.data.text.content === 'MCP reply before-listener-restart'));
 const sentBeforeRestart = sent().length;
 await stop();
 const savedB = roomRecord(home, b.id);
 const { threadId } = savedB.runtime;
 preview = await start(cliFixture?.env);
 await wait(async()=> (await rpc('State')).messageChannels[channel].phase === 'connected');
 check('restart restores account defaults without triggering or replacing explicit Room settings',(await room('profile-room')).settings.prompt==='PERSISTED_ACCOUNT_PROFILE');
 check('restart retains Room settings and history, discards tasks, and never resends', (await messages('chat-a')).length === before && (await tasks('chat-a')).length === 0 && (await room(groupRoom)).settings.prompt === 'UPDATED_ROOM_PROMPT' && sent().length === sentBeforeRestart);
 check('MCP-selected model survives restart', (await room('model-room')).settings.model==='fixture/room-b');
 assert.equal((await rpc('State')).gateway.addr, nextAddress);
 base = 'http://' + nextAddress;
 const beforeResume = trace().length;
 await emit(groupRoom, 'resume-current-context');
 await wait(() => completed(groupRoom, 'resume-current-context'));
 assert(sent().some(x => x.data.text.content === 'MCP reply resume-current-context'));
 check('Agent MCP replies use the running gateway before and after applying a saved port on restart');
 await emit(groupRoom, 'resume-follow');
 await wait(() => completed(groupRoom, 'resume-follow'));
 const resumed = trace().slice(beforeResume);
 const resume = resumed.find(frame => frame.method === 'thread/resume' && frame.params.threadId === threadId);
 assert.equal(resume.params.developerInstructions.split('\n')[0], 'roomid: ' + b.id);
 const firstResumedTurn = resumed.findIndex(frame => frame.method === 'turn/start' && frame.params.clientUserMessageId === 'resume-current-context');
 assert(firstResumedTurn >= 0);
 const beforeResumedTurn = resumed.slice(0, firstResumedTurn);
 const instructionUpdate = beforeResumedTurn.filter(frame => frame.method === 'thread/inject_items' && frame.params.threadId === threadId)
   .flatMap(frame => frame.params.items).filter(item => item.role === 'developer');
 assert.equal(instructionUpdate.length, 1);
 assert(instructionUpdate[0].content[0].text.includes('UPDATED_ROOM_PROMPT'));
 assert.deepEqual(contexts(threadId, beforeResumedTurn), []);
 assert.deepEqual(contexts(threadId, resumed), []);
 check('resuming a Room updates changed instructions and preserves its saved context and stable ID');
 await stop();
 preview = await start(cliFixture?.env);
 await wait(async()=> (await rpc('State')).messageChannels[channel].phase === 'connected');
 const beforeSecondResume = trace().length;
 await emit(groupRoom, 'resume-saved-context');
 await wait(() => completed(groupRoom, 'resume-saved-context'));
 const secondResume = trace().slice(beforeSecondResume);
 assert(secondResume.some(frame => frame.method === 'thread/resume' && frame.params.threadId === threadId));
 assert.deepEqual(contexts(threadId, secondResume), []);
 check('a resumed thread keeps its saved context without a duplicate user item');
 check('no outbound ledger is written for Room sends',!fs.existsSync(path.join(home,'rooms',a.id,'outbound'))&&!fs.existsSync(path.join(home,'rooms',a.id,'deliveries')));
}

(async()=>{try{
 require('./fixtures/room-provider.cjs').seedRoomProvider(home,['room-a','room-b','bad-model','rerouted']);
 const p=await port();base='http://127.0.0.1:'+p;
 await installRoomChannel(p);
 await assert.rejects(sendFixture(home, channel,{input:{msgid:'invalid-single',roomid:'chat-a',msgtype:'text'}}),/INVALID_CHANNEL_BATCH/);
 await emit('chat-a','seed-a');await emit(groupRoom,'seed-b');const a=await room('chat-a'),b=await room(groupRoom);assert.notEqual(a.id,b.id);
 check('channels submit through installed package and Room acknowledgement while automatic processing is off',(await messages('chat-a')).length===1&&(await tasks('chat-a')).length===0&&(await tasks(groupRoom)).length===0);
 if(cliFixture) {await checkRealRoomAgents();report.passed=true;return;}
 if(process.argv[4]==='agents') {await checkRoomAgents();report.passed=true;return;}
 const updatePresentations = presentations => sendFixture(home, channel,{presentations});
 const invalidAvatar = 'http://fixture.invalid/avatar.png';
 await assert.rejects(updatePresentations([
   {roomid:'chat-a',name:'must not apply'},
   {roomid:'presentation-only',avatar:invalidAvatar},
 ]));
 assert.equal((await room('chat-a')).presentation.name, a.presentation.name);
 await assert.rejects(sendFixture(home, channel,{
   presentation:{roomid:groupRoom,name:'stale name',avatar:invalidAvatar},
 }));
 const pendingFile = path.join(home,'state',channel,'unconfirmed.json');
 assert.equal(Object.keys(JSON.parse(fs.readFileSync(pendingFile,'utf8'))).length,2);
 await sendFixture(home, channel,{presentation:{roomid:groupRoom,name:'Room B'}});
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

 const profiles = {
   'member-a': {name:'同名成员',username:'alice',avatar:'https://example.com/alice.jpg'},
   'member-b': {name:'同名成员',avatar:'https://example.com/bob.jpg'},
   'member-no-avatar': {name:'暂无头像',avatar:''},
 };
 await sendFixture(home, channel,{presentation:{roomid:groupRoom,name:'Room B',kind:'group',members:profiles}});
 const details = receipt(await tool('rooms_get',{room_id:b.id}));
 assert.deepEqual(details,{id:b.id,name:'Room B',channel,kind:'group',avatar:'',members:profiles});
 for (const sender of ['member-a','member-b']) {
   await emit(groupRoom,'profile-'+sender,'我的头像链接是什么？',{from:sender});
   const latest = (await messages(groupRoom)).at(-1);
   assert.equal(receipt(await tool('rooms_get',{room_id:b.id})).members[latest.from].avatar,profiles[sender].avatar);
 }
 assert.equal(details.members['member-no-avatar'].avatar,'');
 assert.equal(details.members['missing-member'],undefined);
 assert.deepEqual(receipt(await tool('rooms_get',{room_id:a.id})).members,{});
 check('Room details expose member profiles by message sender ID, distinguish missing avatars and profiles, and omit internal settings');
 await sendFixture(home, channel,{presentation:{roomid:groupRoom,name:'Room B',kind:'group',members:{...profiles,'member-a':{...profiles['member-a'],avatar:'https://example.com/alice-new.jpg'}}}});
 assert.equal(receipt(await tool('rooms_get',{room_id:b.id})).members['member-a'].avatar,'https://example.com/alice-new.jpg');
 for (const id of ['f'.repeat(64),'../outside','']) {
   const result = await tool('rooms_get',{room_id:id});
   assert(result.error || result.result?.isError,JSON.stringify(result));
 }
 assert.equal((await tool('rooms_get',{room_id:b.id},false)).httpStatus,401);
 check('Room details read refreshed channel profiles and reject unknown, invalid and unauthenticated requests');

 if (process.argv[4] === 'details-live') {
   report.coverage = 'Real Codex model discovers Room MCP tools with unchanged production instructions; real host and fixture channel, no external chat delivery.';
   await require('./fixtures/room-details-live.cjs').checkRoomDetails({
     base,home,root,room:b,checks:report.checks,
     emit:message => sendFixture(home,channel,{message:{...message,roomid:groupRoom,msgtime:Date.now()}}),
   });
   report.passed = true;
   return;
 }

 const historyRoom = 'long-history';
 const historyBatch = Array.from({length:3}, (_, i) => ({
   msgid:'history-'+i, roomid:historyRoom, from:'peer', msgtype:'text', historical:true,
   text:{content:String(i).repeat(9000)},
 }));
 await sendFixture(home, channel,{input:historyBatch});
 const historyTail = await rpc('ListRoomMessages',(await room(historyRoom)).id,2);
 assert.deepEqual(historyTail.map(item => [item.msgid,item.text.content]),
   historyBatch.slice(-2).map(item => [item.msgid,item.text.content]));
 assert.equal((await tasks(historyRoom)).length,0);
 check('large historical messages read back in order across storage blocks and never dispatch an Agent');
 await configure('chat-a',{automatic:true,model:'fixture/room-a',prompt:'ROOM_PROMPT_A',context:{seat:'3'}});await configure(groupRoom,{automatic:true,model:'fixture/room-b',prompt:'ROOM_PROMPT_B'});
 assert.deepEqual((await rpc('ListRoomModels',a.id)).map(x=>x.model),['fixture/room-a','fixture/room-b','fixture/bad-model','fixture/rerouted']);
 check('listing Room models reads aicat providers without starting Codex',trace().length===0);
 const channelMetadata={room_type:'direct',local_id:'db-local',server_id:'db-server',sequence:'42',content_type:9,flag:2,tolist:['account-a'],mention_status:'parsed'};
 const messageData={summary:'business summary',context_key:'business-42',mention_ids:['account-a'],sender_remark:'ai.fixture',sender_identity:{authority:'1970325000000000',subject:'fixture'}};
 await emit('chat-a','reply-a','reply-a',{...channelMetadata,...messageData});await emit(groupRoom,'reply-b','reply-b',{room_type:'group'});await wait(async()=> await completed('chat-a','reply-a')&&await completed(groupRoom,'reply-b'));
 let turnA=trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='reply-a'),turnB=trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='reply-b');
 const inputA = turnInput(turnA), inputB = turnInput(turnB);
 const initialFrames = trace();
 const initFor = room => initialFrames.find(frame => frame.method === 'thread/start' &&
   frame.params.developerInstructions.split('\n')[0] === 'roomid: ' + room.id);
 assert.equal(initFor(a).params.model, 'fixture/room-a');
 const groupConfig = initFor(b).params.config;
 assert.equal(initFor(b).params.model, 'fixture/room-b');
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
 check('turn/start receives normalized message content while platform metadata is available in Room history');
 const storedA=roomRecord(home,a.id);check('Room binding, settings and thread state live in rooms.db outside the Room workspace',storedA.id===a.id&&storedA.settings.automatic===true&&storedA.runtime.threadId&&!fs.existsSync(path.join(home,'rooms',a.id,'room.json'))&&!fs.existsSync(path.join(home,'rooms',a.id,'presentation.json'))&&!fs.existsSync(path.join(home,'rooms',a.id,'settings.json'))&&!fs.existsSync(path.join(home,'rooms',a.id,'agent.json')));
 const configFile=path.join(home,'aicat.yaml'),globalConfig=JSON.parse(execFileSync(path.join(path.dirname(binary),'channel-host/bun'),['-e','console.log(JSON.stringify(Bun.YAML.parse(await Bun.file(process.argv.at(-1)).text())))',configFile],{encoding:'utf8'}));
 globalConfig.roomDefaults={automatic:false,model:'fixture/room-a',prompt:'GLOBAL_PROFILE',context:{global:'profile'}};fs.writeFileSync(configFile,JSON.stringify(globalConfig));
 await emit('profile-room','profile-seed');const profileRoom=await room('profile-room');
 await configure('profile-room',{automatic:true});
 assert.equal((await room('profile-room')).settings.prompt,'GLOBAL_PROFILE');
 globalConfig.roomDefaults.prompt='GLOBAL_PROFILE_UPDATED';fs.writeFileSync(configFile,JSON.stringify(globalConfig));
 assert.equal((await room('profile-room')).settings.prompt,'GLOBAL_PROFILE_UPDATED');
 const profileCount=(await messages('profile-room')).length,profileTasks=(await tasks('profile-room')).length;
 await defaults({prompt:'CHANNEL_PROFILE_ONE',context:{self_avatar:'https://avatars.fixture.test/one.png'}});
 assert.equal((await room('profile-room')).settings.prompt,'CHANNEL_PROFILE_ONE');
 assert.equal((await room('chat-a')).settings.prompt,'ROOM_PROMPT_A');
 assert.equal((await room('profile-room')).settings.model,'fixture/room-a');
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
 globalConfig.roomDefaults={automatic:false,model:'fixture/room-a'};fs.writeFileSync(configFile,JSON.stringify(globalConfig));
 fs.writeFileSync(path.join(root,'codex-gates.json'),JSON.stringify(['config-held']));
 await emit('chat-a','config-held');await wait(()=>completed('chat-a','config-held','running'));
 await configure('chat-a',{model:'fixture/room-b',prompt:'ROOM_PROMPT_CHANGED'});await emit('chat-a','config-follow');await pause(150);
 assert(!(trace().some(x=>x.method==='turn/steer'&&x.params.input[0].text.includes('config-follow'))));
 fs.writeFileSync(path.join(root,'codex-gates.json'),'[]');await wait(async()=> await completed('chat-a','config-held')&&await completed('chat-a','config-follow'));
 check('configuration changes do not steer the old turn; the subsequent task uses its new model',trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='config-held').params.model==='fixture/room-a'&&trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='config-follow').params.model==='fixture/room-b');
 await emit('model-room','model-seed');
 await configure('model-room',{automatic:true,model:'fixture/room-a',prompt:'MODEL_PROMPT',context:{keep:'value'}});
 const modelRoom = await room('model-room');
 const currentHeaders = {'X-Aicat-Room':modelRoom.id,'X-Aicat-Channel':channel,'X-Aicat-Scope':modelRoom.source};
 const beforeModelErrors = JSON.stringify(roomRecord(home,modelRoom.id));
 for (const [args,headers] of [
   [{model:'fixture/room-b'},{}],
   [{model:'fixture/room-b'},{...currentHeaders,'X-Aicat-Scope':'wrong-account'}],
   [{model:'fixture/room-b'},{...currentHeaders,'X-Aicat-Channel':'wrong-channel'}],
   [{model:'fixture/room-b'},{...currentHeaders,'X-Aicat-Room':'not-a-room'}],
   [{model:'missing-model'},currentHeaders],
   [{model:'Room B'},currentHeaders],
   [{model:''},currentHeaders],
 ]) {
   assert((await tool('rooms_model_set',args,true,headers)).result.isError);
   assert.equal(JSON.stringify(roomRecord(home,modelRoom.id)),beforeModelErrors);
 }
 assert.equal((await tool('rooms_model_set',{model:'fixture/room-b'},false,currentHeaders)).httpStatus,401);
 await rpc('SetProviderModels','fixture',['room-a']);
 assert((await tool('rooms_model_set',{model:'fixture/room-b'},true,currentHeaders)).result.isError);
 assert.equal(JSON.stringify(roomRecord(home,modelRoom.id)),beforeModelErrors);
 await rpc('SetProviderModels','fixture',['room-a','room-b','bad-model','rerouted']);
 check('model switching rejects missing or mismatched Room context, unknown IDs, empty models and disabled provider models without changing settings');
 fs.writeFileSync(path.join(root,'codex-gates.json'),JSON.stringify(['model-switch-confirmation']));
 await emit('model-room','model-switch','switch-model:fixture/room-b');
 await wait(async()=> (await room('model-room')).settings.model==='fixture/room-b');
 assert(await completed('model-room','model-switch','running'));
 const duringSwitch = roomRecord(home,modelRoom.id);
 assert.equal(duringSwitch.runtime.model,'fixture/room-a');
 assert.deepEqual((await room('model-room')).settings,{...modelRoom.settings,model:'fixture/room-b'});
 assert.equal((await room(groupRoom)).settings.model,'fixture/room-b');
 await emit('model-room','model-follow');await pause(200);
 assert(!trace().some(frame=>frame.method==='turn/steer'&&frame.params.input[0].text.includes('model-follow')));
 assert(!trace().some(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='model-follow'));
 fs.writeFileSync(path.join(root,'codex-gates.json'),'[]');
 await wait(async()=> await completed('model-room','model-switch')&&await completed('model-room','model-follow'));
 const modelSwitchTurn = trace().find(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='model-switch');
 const modelFollowTurn = trace().find(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='model-follow');
 assert.equal(modelSwitchTurn.params.model,'fixture/room-a');
 assert.equal(modelFollowTurn.params.model,'fixture/room-b');
 assert.notEqual(modelSwitchTurn.params.threadId,modelFollowTurn.params.threadId);
 assert(sent().some(row=>row.data.text.content==='已切换，下一条消息开始使用 fixture/room-b'));
 assert((await messages('model-room')).some(row=>row.msgid==='model-switch'));
 assert.deepEqual(contexts(modelFollowTurn.params.threadId),[{keep:'value'}]);
 await emit('model-room','model-same','switch-model:fixture/room-b');await wait(()=>completed('model-room','model-same'));
 await emit('model-room','model-same-follow');await wait(()=>completed('model-room','model-same-follow'));
 assert.equal(trace().find(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='model-same-follow').params.threadId,modelFollowTurn.params.threadId);
 check('Agent discovers models and switches its own Room through MCP; confirmation stays on the old model, next message waits for a new-model thread, and repeating the same switch reuses that thread');
 await emit('chat-a','steer-held','hold-agent');
 await wait(()=>completed('chat-a','steer-held','running'));
 await sendFixture(home, channel, { input: [
   { msgid: 'steer-peer', from: 'peer', roomid: 'chat-a', msgtype: 'text', text: { content: 'first in batch' } },
   { msgid: 'steer-follow', from: 'peer', roomid: 'chat-a', msgtype: 'text', text: { content: 'release-agent' }, ...channelMetadata, room_type: undefined },
 ] });
 await wait(async()=> await completed('chat-a','steer-held')&&await completed('chat-a','steer-peer')&&await completed('chat-a','steer-follow'));
 const steer = turnInput(trace().find(frame => frame.method === 'turn/steer' && frame.params.input[0].text.includes('steer-follow')));
 const modelThread = trace().find(frame => frame.method === 'turn/start' &&
   frame.params.clientUserMessageId === 'config-follow').params.threadId;
 assert.notEqual(modelThread, turnA.params.threadId);
 assert.deepEqual(contexts(turnA.params.threadId), [{ seat: '3' }]);
 assert.deepEqual(contexts(modelThread), [{ seat: '3' }]);
 assert.deepEqual(Object.keys(steer).sort(), Object.keys(inputA).sort());
 assert.deepEqual(steer.trigger_messages.map(message => [message.msgid, message.from]), [['steer-peer', 'peer'], ['steer-follow', 'peer']]);
 for (const message of [firstTrigger, ...steer.trigger_messages]) {
   assert(!Object.hasOwn(message, 'roomid') && !Object.hasOwn(message, 'room_type') && !Object.hasOwn(message, 'trigger_reason'));
 }
 const follow = steer.trigger_messages[1];
 check('a batch from the same caller steers the Room once with normalized messages',follow.text.content==='release-agent'&&Object.keys(channelMetadata).every(key=>!Object.hasOwn(follow,key)));
 const fromCaller = (msgid, subject) => ({ msgid, roomid: 'profile-room', room_type: 'direct', from: 'peer',
   sender_identity: {authority: '12345', subject}, msgtype: 'text', text: {content: msgid} });
 fs.writeFileSync(path.join(root,'codex-gates.json'), JSON.stringify(['caller-held']));
 await sendFixture(home, channel, {input: [fromCaller('caller-held','alice')]});
 await wait(() => trace().some(frame => frame.params?.clientUserMessageId === 'caller-held'));
 await sendFixture(home, channel, {input: [fromCaller('caller-next','bob'), fromCaller('caller-back','alice')]});
 await pause(150);
 assert(!trace().some(frame => frame.method === 'turn/steer' && frame.params.input[0].text.includes('caller-next')));
 fs.writeFileSync(path.join(root,'codex-gates.json'), '[]');
 await wait(() => completed('profile-room','caller-back'));
 const callers = trace().filter(frame => frame.method === 'turn/start' && frame.params.clientUserMessageId.startsWith('caller-'));
 assert.deepEqual(callers.map(frame => turnInput(frame).trigger_messages.map(m => m.sender_identity.subject)), [['alice'],['bob'],['alice']]);
 assert.equal(new Set(callers.map(frame => frame.params.threadId)).size, 3);
 check('different private identities never share a batch, running turn or model thread');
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
 await configure('chat-a',{model:''});await emit('chat-a','default-model');await wait(()=>completed('chat-a','default-model','failed'));
 check('missing Room model fails visibly without falling back to the personal Codex default',!trace().some(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='default-model'));
 await configure('chat-a',{model:'fixture/room-a'});
 await checkInboundStorage(a, storedTrigger);
 await checkDispatchRules(a);
 await checkDelivery(a);
 await configure(groupRoom,{model:'fixture/bad-model'});await emit(groupRoom,'model-error');await wait(()=>completed(groupRoom,'model-error','failed'));await configure(groupRoom,{model:'fixture/rerouted'});await emit(groupRoom,'rerouted');await wait(()=>completed(groupRoom,'rerouted'));check('an unavailable model fails visibly while a Codex model reroute still completes the turn',!sent().some(x=>x.data.text.content==='MCP reply model-error')&&sent().some(x=>x.data.text.content==='MCP reply rerouted'));
 await configure(groupRoom,{model:'fixture/room-b',context:{seat:'B'}});await emit(groupRoom,'snap-1','first hand state',{context_key:'hand-one',summary:'第一局状态'});await wait(()=>completed(groupRoom,'snap-1'));await emit(groupRoom,'snap-new-hand','updated hand state',{context_key:'hand-one',summary:'第一局新状态'});await wait(()=>completed(groupRoom,'snap-new-hand'));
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
 await checkRestart(a, b, p, before);
 await checkRoomAgents();
 await defaults({prompt:'ACCOUNT_A_PROFILE'});
 await rpc('SetExtensionEnabled',channel,false);assert((await tool('messages_send',sendArgs(a.id,'off'))).result.isError);await rpc('UninstallExtension',channel);check('disabled or uninstalled channel rejects sending and retains Room history',(await messages('chat-a')).length===before);
 await rpc('InstallExtension',channel);await rpc('ConfigureMessageChannel',channel,{accountId:'',secret:'',values:{account:'account-b'}});await rpc('SetExtensionEnabled',channel,true);await wait(async()=> (await rpc('State')).messageChannels[channel].phase==='connected');await emit('chat-a','account-b-seed');assert.equal((await room('chat-a')).settings.prompt,'');const isolated=(await list()).filter(x=>x.conversation==='chat-a'&&x.channel===channel);check('same conversation under another account creates isolated Room with safe defaults',isolated.length===2&&isolated.some(x=>x.id!==a.id&&!x.settings.automatic));const old=await tool('messages_send',sendArgs(a.id,'old'));check('old account task cannot send into another account Room',old.result.isError);
 await rpc('SetExtensionEnabled',channel,false);await rpc('InstallChannelPackage',{...descriptor('room-channel'),version:'1.0.1'});
 check('an installed third-party channel updates to a separately versioned NPM package without changing Room history',(await rpc('State')).extensions.find(x=>x.id===channel).installedVersion==='1.0.1'&&rows(path.join(home,'rooms',a.id,'context/messages.log')).length===before);
 report.passed=true;
 }catch(e){report.error=e.stack;if(page){report.failureBody=await page.locator('body').innerText().catch(()=> '');await page.screenshot({path:path.join(root,'failure.png'),fullPage:true}).catch(()=>{});}throw e;}finally{await stop();if(cliFixture)await new Promise(r=>cliFixture.server.close(r));if(browser)await browser.close();if(server)await new Promise(r=>server.close(r));fs.writeFileSync(path.join(root,'report.json'),JSON.stringify(report,null,2),{mode:0o600});console.log(JSON.stringify({passed:report.passed,checks:report.checks.length,root}));}})().catch(e=>{console.error(e);process.exitCode=1;});
