let key;
const { sendFixture } = require("./fixtures/channel-control.cjs");
const { sleep: pause, freePort: port, launchBrowser } = require("./lib/harness.cjs");
const fs=require('node:fs'),path=require('node:path'),http=require('node:http'),crypto=require('node:crypto');
const {execFileSync}=require('node:child_process'),assert=require('node:assert/strict');
const { roomScenario, rows, roomRecord } = require("./fixtures/room.cjs");
const { binary, root, home, report, check, channel, start, stop, rpc, wait,
  emit, list, room, configure, executions, completed, sent: channelSends } = roomScenario("rooms", {
  coverage: 'Real Bun NPM installation, Channel API v1, Room storage/dispatch, authenticated HTTP MCP and headless UI. Channel, Codex and ACP agents are protocol fixtures; no native UI or live delivery.',
});
const hash=s=>crypto.createHash('sha256').update(s).digest('hex');
let cliFixture;
let browser,server,preview,base,registry,page;
const groupRoom='S:account-a_group';
async function messages(conversation){return rows(path.join(home,'rooms',(await room(conversation)).id,'context/messages.log'));}
const { roomMCP } = require("./lib/mocks.cjs");
const tool = (name, args, auth, headers) => roomMCP(home, new URL(base).port, name, args, {auth, headers});
const sendArgs=(target,text)=>({target_room_id:target,text});
const receipt=r=>r.result?.structuredContent||JSON.parse(r.result.content[0].text);
async function checkRoomAgents() {
 const name = 'acp-room';
 const agentPackage = require("./suites/extensions/_helpers.cjs").buildTarball(root,"agent",{
   "package.json": JSON.stringify({
     name:"@fixture/agent", version:"1.0.0", bin:{agent:"index.cjs"},
     aicat:{api:1,id:"packaged",agent:{protocol:"acp",bin:"agent",modelApi:"chat",args:[root,"resume"],roomArgs:["${roomDir}","room=${roomId}"]}},
   }),
   "index.cjs": fs.readFileSync("e2e/fixtures/acp-room-agent.cjs"),
 });
 assert.equal(await rpc("InstallExtensionSource",{source:agentPackage.file}),"packaged");
 const state=await rpc("State");
 assert.equal(state.extensions.find(x=>x.id==="packaged").packageFormat,"agent");
 assert(!state.messageChannels.packaged);
 assert(!fs.existsSync(path.join(root,"acp.jsonl")));
 await emit(name, 'acp-seed');
 const id = await configure(name, {automatic:true,agent:'codex',model:'fixture/room-b'});
 await emit(name,'reset-model','switch-model:default');
 await wait(()=>completed(name,'reset-model'));
 assert.equal((await room(name)).settings.model,'fixture/room-a');
 assert(!(await room(name)).modelOverride);
 await rpc('SetAgentDefaultModel','load','load-model');
 await emit('defaults','defaults-seed');
 await rpc('SetDefaultAgent','load');
 assert.equal((await room('defaults')).settings.agent,'load');
 assert.equal((await room('defaults')).settings.model,'load-model');
 assert.equal((await room(name)).settings.agent,'codex');
 await rpc('SetDefaultAgent','codex');
 check('Room can restore Agent defaults through MCP and follow the global Agent independently');
 await emit(name,'acp-old-codex');
 await wait(()=>completed(name,'acp-old-codex'));
 browser ??= await launchBrowser();
 page = await browser.newPage({viewport:{width:1280,height:1000}});
 await page.goto(preview);
 await page.waitForFunction(() => !!window.desktop?.state());
 await page.locator('#nav-messages').click();
 await page.locator(`[data-room-id="${id}"]`).click();
 await page.locator('#room-drawer-toggle[aria-expanded=false]').click();
 const installed = async () => (await rpc('State')).extensions.filter(x=>x.packageFormat==='agent'&&x.installed).map(x=>x.id).sort();
 const select = page.locator('#room-agent'), models=page.locator('#room-model');
 assert.deepEqual(await installed(),['codex','load','packaged','resume']);
 const frames=()=>rows(path.join(root,'acp.jsonl'));
 for(const agent of ['load','resume']) {
   await select.selectOption(agent);
   await models.locator(`option[value="${agent}-model"]`).waitFor({state:'attached'});
   assert.equal(await models.inputValue(),'');
   await models.selectOption(agent+'-model');
   await wait(async()=> (await room(name)).settings.model===agent+'-model');
   const first=agent+'-first', next=agent+'-next';
   await emit(name,first);
   await wait(()=>frames().some(f=>f.msg===first));
   await emit(name,next);
   if(agent==='load') {
     assert((await messages(name)).some(m => m.msgid === next));
     assert(!frames().some(f=>f.msg===next));
     fs.writeFileSync(path.join(root,'acp-release'),'');
   }
   await wait(()=>[first,next].every(msg=>channelSends().some(x=>x.roomid===name&&x.text.content==='ACP reply '+msg)));
   const sessions=frames().filter(f=>f.agent===agent&&f.room===id);
   assert.deepEqual(sessions.map(f=>f.method),['session/new','session/'+agent]);
   assert.equal(sessions[0].sessionId,sessions[1].sessionId);
   const sent=channelSends();
   for(const msg of [first,next]) assert.equal(sent.filter(x=>x.roomid===name&&x.text.content==='ACP reply '+msg).length,1);
   assert(!sent.some(x=>x.text.content==='ACP ordinary output'));
   check(agent+' Room selection, model reset, session continuity and explicit MCP delivery');
   const edited = agent+'-edited';
   await configure(name, {prompt:edited});
   await emit(name, edited);
   await wait(()=>channelSends().some(x=>x.roomid===name&&x.text.content==='ACP reply '+edited));
   const fresh = frames().findLast(f=>f.agent===agent&&f.room===id);
   assert.equal(fresh.method,'session/new');
   assert.notEqual(fresh.sessionId,sessions[0].sessionId);
   check(agent+' starts a fresh ACP session when Room instructions change');
 }
 await rpc('SetAgentDefaultModel','packaged','fixture/room-b');
 await select.selectOption("packaged");
 await models.locator('option[value="fixture/room-b"]').waitFor({state:'attached'});
 await wait(async()=> (await room(name)).settings.model==="fixture/room-b");
 assert.equal(await models.inputValue(),'');
 await emit(name,"packaged-turn");
 await wait(()=>channelSends().some(x=>x.roomid===name&&x.text.content==="ACP reply packaged-turn"));
 await configure(name,{agent:"codex",model:"fixture/room-b"});
 await checkCodexSources(name, id);
 await configure(name,{agent:"packaged",model:"fixture/room-b"});
 await rpc("UninstallExtension","packaged");
 assert(!(await installed()).includes("packaged"));
 await assert.rejects(rpc("ListRoomModels",id));
 assert.equal((await room(name)).settings.agent,"packaged");
 await configure(name,{agent:"codex",model:"fixture/room-b"});
 check("An installed ACP package lists models, handles a Room turn and unregisters while preserving Room data");
 await page.screenshot({path:path.join(root,'room-agents.png'),fullPage:true});
 await page.close();
 page=undefined;
}

async function checkCodexSources(name,id){
 const expectPrivate=async()=>{
   for(const endpoint of ["responses","chat/completions","messages"]){
     const res=await fetch(base+"/v1/"+endpoint,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({model:"@chatgpt/account-a"})});
     assert.equal(res.status,400);
   }
 };
 const gatewayAccounts=async()=> (await (await fetch(base+"/v1/models")).json()).data.filter(m=>m.id.startsWith("@chatgpt/")).map(m=>m.id);
 const field=page.locator("#agent-default-model"), models=page.locator("#room-model");
 const openExtension=async()=>{
   await page.locator("#nav-extensions").click();
   if(!await field.isVisible())await page.locator("#directory-extension-codex").click();
 };
 const openRoom=async()=>{
   await page.locator("#nav-messages").click();
   await page.locator('[data-room-id="'+id+'"]').click();
   if (!await models.isVisible()) await page.locator("#room-drawer-toggle[aria-expanded=false]").click();
 };
 const options=async(field,value)=>{
   await field.locator('option[value="'+value+'"]:enabled').waitFor({state:"attached",timeout:6000});
   return (await field.locator("option").allTextContents()).map(s=>s.trim());
 };
 const lastTurn=()=>trace().findLast(f=>f.method==="turn/start"&&f.roomID===id);
 await openExtension();
 assert.equal(await field.inputValue(),"fixture/room-a");
 await page.locator("#agent-login").click();
 await page.locator("#agent-logout").waitFor();
 await page.getByText("已登录 · 仅供 Codex 使用").waitFor();
 assert.deepEqual(await gatewayAccounts(),[]);
 await expectPrivate();
 await rpc("SetAgentDefaultModel","packaged","fixture/room-b");
 const labels=await options(field,"@chatgpt/account-b");
 assert(labels.includes("Account Beta · ChatGPT")&&labels.includes("room-a · Room fixture"));
 assert.equal(await field.inputValue(),"fixture/room-a");
 assert.equal((await room(name)).settings.model,"fixture/room-b");
 await page.screenshot({path:path.join(root,"codex-all.png")});
 assert.equal(await page.locator("#agent-provider").count(),0);
 await field.selectOption("@chatgpt/account-a");
 await wait(async()=>await field.inputValue()==="@chatgpt/account-a");
 assert.equal((await room(name)).settings.model,"fixture/room-b");
 await configure(name,{model:""});
 assert.equal((await room(name)).settings.model,"@chatgpt/account-a");
 const gate=path.join(root,"codex-gates.json");
 fs.writeFileSync(gate,JSON.stringify(["account-default"]));
 await emit(name,"account-default");
 await wait(()=>lastTurn()?.params.input[0].text.includes("account-default"));
 assert.equal(lastTurn().params.model,"account-a");
 await assert.rejects(rpc("AgentAccount","codex","logout"));

 fs.writeFileSync(gate,"[]");
 await wait(()=>completed(name,"account-default"));
 check("Native model slugs reach Codex, explicit Room choices survive Agent changes and active turns block sign-out");
 await field.selectOption("@chatgpt/account-b");
 await wait(async()=> (await room(name)).settings.model==="@chatgpt/account-b");
 await page.screenshot({path:path.join(root,"codex-account.png")});
 await openRoom();
 assert.deepEqual((await options(models,"@chatgpt/account-b")).slice(0,3),["跟随 Agent · Account Beta · ChatGPT","Account Alpha · ChatGPT","Account Beta · ChatGPT"]);
 await emit(name,"account-switch","switch-model:@chatgpt/account-a");
 await wait(()=>completed(name,"account-switch"));
 await wait(async()=> (await models.inputValue())==="@chatgpt/account-a");
 await emit(name,"account-next");
 await wait(()=>completed(name,"account-next"));
 assert.equal(lastTurn().params.model,"account-a");
 const thread=lastTurn().params.threadId;
 assert.deepEqual(await gatewayAccounts(),[]);
 await expectPrivate();
 assert((await rpc("ListRoomModels",id)).some(x=>x.model==="@chatgpt/account-b"));
 assert(!(await rpc("ListAgentModels","packaged")).some(x=>x.model.startsWith("@chatgpt/")));
 await emit(name,"private-next");
 await wait(()=>completed(name,"private-next"));
 assert.equal(lastTurn().params.threadId,thread);
 await assert.rejects(rpc("SetAgentDefaultModel","packaged","@chatgpt/account-a"));
 check("Codex sign-in keeps the native catalog private across model changes.");
 await openExtension();
 await options(field,"fixture/room-b");
 await openRoom();
 assert((await options(models,"fixture/room-b")).includes("Account Alpha · ChatGPT"));
 await page.screenshot({path:path.join(root,"codex-room.png")});
 await models.selectOption("fixture/room-b");
 await wait(async()=> (await room(name)).settings.model==="fixture/room-b");
 await emit(name,"account-to-api");
 await wait(()=>completed(name,"account-to-api"));
 assert.equal(lastTurn().params.model,"fixture/room-b");
 assert.notEqual(lastTurn().params.threadId,thread);
 await openExtension();
 await page.locator("#agent-logout").click();
 await page.locator("#dialog footer button").last().click();
 await page.locator("#agent-login").waitFor();
 await wait(async()=>!(await rpc("ListRoomModels",id)).some(m=>m.model.startsWith("@chatgpt/")));
 assert.equal((await room(name)).settings.model,"fixture/room-b");
 const attempts=()=>trace().filter(x=>x.method==="account/login/start").length;
 const before=attempts();
 const hold=path.join(home,"agents/codex/account","hold-login");
 fs.writeFileSync(hold,"");
 await page.locator("#agent-login").click();
 await wait(()=>attempts()===before+1);
 await page.locator("#agent-cancel").click();
 await page.locator("#agent-login:enabled").waitFor();
 assert.equal(await page.locator(".agent-detail [role=alert]").count(),0);
 fs.unlinkSync(hold);
 await page.locator("#agent-login").click();
 await page.locator(".agent-detail [role=alert]").waitFor();
 assert.equal(attempts(),before+2);
 assert.deepEqual(await gatewayAccounts(),[]);
 check("Cancel and retry stay in the extension and preserve sign-out.");
 await rpc("SetAgentDefaultModel","codex","fixture/room-a");
 check("Native and API catalogs coexist, MCP switching and Room overrides use distinct threads and survive sign-out");
}

async function checkRealRoomAgents() {
  for (const agent of Object.keys(cliFixture.commands)) {
    const name = 'real-' + agent;
    await emit(name, 'seed-' + agent);
    const id = await configure(name,{automatic:true,agent,model:''});
    cliFixture.prepareRoom(agent, path.join(home,'rooms',id));
    const models = await rpc('ListRoomModels',id);
    check(agent + ' real CLI exposes model choices', models.length > 0);
    let session;
    for (const turn of ['one','two']) {
      const msg = name + '-' + turn;
      await emit(name,msg);
      await wait(()=>channelSends().some(x=>x.roomid===name&&x.text.content==='Real CLI '+msg),100000);
      const record = roomRecord(home, id);
      assert.equal(record.runtime.agent,agent);
      assert(record.runtime.threadId);
      session ??= record.runtime.threadId;
      assert.equal(record.runtime.threadId,session);
      const sent = channelSends().filter(x => x.roomid===name && x.text.content==='Real CLI '+msg);
      check(agent+' real CLI delivers reply '+turn+' through Room MCP',sent.length===1);
    }
  }
}

const descriptor=name=>({id:'fixture.'+name,name,package:'@fixture/'+name,version:'1.0.0',format:'aicat',registry,publisher:'fixture',summary:'协议夹具'});
const trace=()=>rows(path.join(root,'codex-trace.jsonl'));
const sent=channelSends;
const turnInput = frame => JSON.parse(frame.params.input[0].text);
const contexts = (threadID, frames = trace()) => frames
   .filter(frame => frame.method === 'thread/inject_items' && frame.params.threadId === threadID)
   .flatMap(frame => frame.params.items)
   .filter(item => item.role === 'user')
   .map(item => JSON.parse(item.content[0].text).room_context);

async function installRoomChannel(p) {
 const codex = require("./fixtures/codex-launcher.cjs").installCodex(root);
 if(process.argv[4]==='agents-cli') {
   cliFixture=await require('./fixtures/room-agent-model.cjs').startRoomAgentModel(root);
   report.coverage='Two Room turns per configured ACP CLI, isolated credentials, loopback model responses and authenticated MCP delivery to a fixture channel.';
 }
 const commands = cliFixture?.commands ?? Object.fromEntries(['resume','load'].map(id => [id, {
   command: process.execPath,
   args: [path.resolve('e2e/fixtures/acp-room-agent.cjs'),root,id],
   roomArgs: ['${roomDir}', 'room=${roomId}'],
 }]));
 const providers=require('./fixtures/room-provider.cjs').seedRoomProvider(home,['room-a','room-b','bad-model','rerouted']);
 fs.writeFileSync(path.join(home,'aicat.yaml'),JSON.stringify({providers,ui:{language:'zh-Hans',theme:'light'},gateway:{addr:'127.0.0.1:'+p},systemProxy:{enabled:false},extensions:{traffic:{enabled:false},codex:{defaultModel:'fixture/room-a'}},messageExecution:{triggerMaxAge:'15m'},roomDefaults:{automatic:false}}));
 fs.writeFileSync(path.join(root,'os-state.json'),JSON.stringify({services:[],trusted:true,recordProxyWrites:true}));
 const archives={};
 for(const [name,api] of [['room-channel',4],['bad-channel',1],['bad-entry',4],['bad-template',4],['bad-field',4],['bad-status',4]]){
  const dir=path.join(root,name,'package');fs.mkdirSync(dir,{recursive:true});
  fs.writeFileSync(path.join(dir,'package.json'),JSON.stringify({name:'@fixture/'+name,version:'1.0.0',type:'module',scripts:{postinstall:"touch INSTALL_SCRIPT_RAN"},aicat:{api,channel_id:'fixture.'+name,id:'fixture.'+name,scenes:{direct:'SCENE_DIRECT',group:'SCENE_GROUP'},entry:name==='bad-entry'?'../index.mjs':'index.mjs',fields:[{key:'accountId',type:'string',required:true,label:'账号'},...(name==='bad-field'?[{key:'a.b',type:'string'}]:[])],statusMessages:name==='bad-status'?{en:{INVALID:'x'.repeat(1025)}}:undefined,room:{automatic:name==='bad-template',trigger:{chat:{enabled:true},regex:{enabled:true,pattern:'.*'}}}}}));
  fs.copyFileSync(path.join(__dirname, "fixtures/channel-control.cjs"), path.join(dir, "channel-control.cjs"));
  fs.writeFileSync(path.join(dir,'index.mjs'),`import {fixtureChannel} from './channel-control.cjs';fixtureChannel()`);
  const tgz=path.join(root,name+'.tgz');execFileSync('tar',['-czf',tgz,'-C',path.dirname(dir),'package']);archives[name]=fs.readFileSync(tgz);
 }
 const versionDir=path.join(root,'room-channel-v2','package');fs.mkdirSync(path.dirname(versionDir),{recursive:true});fs.cpSync(path.join(root,'room-channel','package'),versionDir,{recursive:true});const versionManifest=JSON.parse(fs.readFileSync(path.join(versionDir,'package.json')));versionManifest.version='1.0.1';fs.writeFileSync(path.join(versionDir,'package.json'),JSON.stringify(versionManifest));const versionArchive=path.join(root,'room-channel-v2.tgz');execFileSync('tar',['-czf',versionArchive,'-C',path.dirname(versionDir),'package']);archives['room-channel-v2']=fs.readFileSync(versionArchive);
 server=http.createServer((req,res)=>{const name=['bad-channel','bad-entry','bad-template','bad-field','bad-status'].find(n=>req.url.includes(n))||'room-channel';if(req.url.endsWith('.tgz'))return res.end(archives[req.url.includes('room-channel-v2')?'room-channel-v2':name]);const v={name:'@fixture/'+name,'dist-tags':{latest:'1.0.0'},versions:{'1.0.0':{name:'@fixture/'+name,version:'1.0.0',dist:{tarball:registry+'/'+name+'.tgz',shasum:crypto.createHash('sha1').update(archives[name]).digest('hex')}}}};if(name==='room-channel')v.versions['1.0.1']={name:'@fixture/room-channel',version:'1.0.1',dist:{tarball:registry+'/room-channel-v2.tgz',shasum:crypto.createHash('sha1').update(archives['room-channel-v2']).digest('hex')}};res.setHeader('Content-Type','application/json');res.end(JSON.stringify(v));});
 await new Promise(r=>server.listen(0,'127.0.0.1',r));registry='http://127.0.0.1:'+server.address().port;
 preview = await require('./fixtures/codex-launcher.cjs').startWithCodex(root,start,rpc,codex,cliFixture?.env);
 for (const [id, {command,args,roomArgs}] of Object.entries(commands)) {
   const archive = require('./suites/extensions/_helpers.cjs').buildTarball(root,'agent-'+id,{
     'package.json':JSON.stringify({name:'@fixture/'+id,version:'1.0.0',bin:{agent:'index.mjs'},
       aicat:{api:1,id,agent:{protocol:'acp',bin:'agent',args,roomArgs}}}),
     'index.mjs':`const child = Bun.spawn([${JSON.stringify(command)}, ...process.argv.slice(2)], {
       env: ${JSON.stringify(cliFixture?.env)}, stdin: "inherit", stdout: "inherit", stderr: "inherit"
     }); process.exit(await child.exited);`,
   });
   await rpc('InstallExtensionSource',{source:archive.file});
 }
 await assert.rejects(rpc('InstallChannelPackage',descriptor('bad-channel')));
 check('unsupported channel API is rejected during actual NPM installation',!fs.existsSync(path.join(home,'plugins/fixture.bad-channel/current.json')));
 for(const name of ['bad-entry','bad-template','bad-field','bad-status'])await assert.rejects(rpc('InstallChannelPackage',descriptor(name)));
 await assert.rejects(rpc('InstallChannelPackage',{...descriptor('version-tag'),version:'latest'}));
 check('installation rejects escaping entry points, self-authorized templates, execution settings in channel fields and non-fixed versions');
 await rpc('InstallChannelPackage',descriptor('room-channel'));
 check('third-party NPM channel installs without rebuilding host and installation scripts stay disabled',!fs.existsSync(path.join(home,'extensions',channel,'1.0.0/node_modules/@fixture/room-channel/INSTALL_SCRIPT_RAN')));
 ({id:key}=await rpc('ConfigureMessageChannel',channel,{accountId:'',secret:'',values:{accountId:'account-a'}}));await rpc('SetExtensionEnabled',key,true);await wait(async()=> (await rpc('State')).messageChannels[key].phase==='connected');
}

async function checkInboundStorage(a, storedTrigger) {
 const replayData={...storedTrigger,msgid:'replayed-room-record',msgtime:Date.now()-1200000};
 await sendFixture(home,channel,{messages:[replayData,{...replayData,text:{content:'changed'}}]});
 assert.deepEqual((await messages('chat-a')).filter(m=>m.msgid===replayData.msgid).map(m=>m.text.content),[replayData.text.content,'changed']);
 check('each delivery is stored independently, even with the same platform message ID');
 const invalidSettings={model:'bad\nmodel'};await assert.rejects(rpc('UpdateRoomSettings',a.id,invalidSettings));
 const unknownSettings=await fetch(base+'/api/rooms/'+a.id+'/settings',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({...a.settings,source:'forged'})});assert.equal(unknownSettings.status,400);
 check('invalid Room settings and source mutation are rejected without saving',(await room('chat-a')).settings.model==='fixture/room-a');
}

async function checkDispatchRules(a) {
 check('MCP messages_send invokes the channel sender without writing Agent output into messages.log',sent().some(x=>x.text.content==='MCP reply reply-a')&&!(await messages('chat-a')).some(x=>x.self||x.from==='codex'));
 const sentToGroup = () => sent().filter(event => event.roomid === groupRoom);
 async function expectSilent(id, extra = {}, conv = 'chat-a') {
   const before = sent().length;
   await emit(conv, id, 'ordinary-only', extra);
   await wait(() => completed(conv, id));
   assert.equal(sent().length, before, id + ' should not send any message');
 }
 await expectSilent('ordinary');
 check('ordinary Agent output completes the task without a channel send');
 const c=(await executions('chat-a')).length;await emit('chat-a','old','old',{msgtime:Date.now()-1200000});await emit('chat-a','self','self',{from:'account-a'});await emit('chat-a','historical','historical',{msgtime:Date.now()-1200000});await pause(250);check('records older than the configured trigger window, historical and self records are stored without starting tasks while the self trigger is off',(await executions('chat-a')).length===c&&(await messages('chat-a')).some(x=>x.msgid==='old')&&(await messages('chat-a')).some(x=>x.msgid==='self'&&x.from==='account-a'&&!('self' in x)));await emit('chat-a','older-in-window','older-in-window',{msgtime:Date.now()-720000});await wait(()=>completed('chat-a','older-in-window'));check('messageExecution.triggerMaxAge widens the window beyond the 10m default',true);
 await configure('chat-a',{trigger:{chat:{enabled:false},regex:{enabled:true,pattern:'.*'},self:{enabled:true,pattern:'^self-run'}}});await emit('chat-a','self-skip','self-skip',{from:'account-a'});await emit('chat-a','self-run','self-run',{from:'account-a'});await wait(()=>completed('chat-a','self-run'));
 check('self trigger only dispatches matching self messages',!(await executions('chat-a')).some(t=>t.message==='self-skip')&&sent().some(x=>x.text.content==='MCP reply self-run'));
 await emit('chat-a','regex-peer','a matching message',{room_type:'group'});
 await wait(()=>completed('chat-a','regex-peer'));
 await configure('chat-a',{trigger:{chat:{enabled:true},regex:{enabled:false,pattern:''},self:{enabled:false,pattern:''}}});
 const group = {};
 await configure(groupRoom,{trigger:{chat:{enabled:true},regex:{enabled:false,pattern:''},self:{enabled:false,pattern:''}}});
 await emit(groupRoom,'group-plain','plain',group);
 await emit(groupRoom,'group-all','@all',{...group,mention_all:true});
 await emit(groupRoom,'group-me','@account-a',{...group,mention_ids:['account-a']});
 await wait(()=>completed(groupRoom,'group-me'));
 await emit('chat-a','image-direct','',{msgtype:'image',text:undefined,image:{width:300}});
 const archiveLink = { title: '归档链接标题', description: '归档摘要', link_url: 'https://example.invalid/doc', image_url: 'https://example.invalid/cover.png' };
 const archiveCard = { corpname: '示例企业', userid: 'zhangsan' };
 const archiveNews = { item: [{ title: '图文一', description: '图文摘要', url: 'https://example.invalid/news/1', picurl: 'https://example.invalid/news/1.png' }] };
 await emit('chat-a','archive-link','',{room_type:'direct',action:'send',msgtype:'link',text:undefined,link:archiveLink});
 await wait(()=>completed('chat-a','archive-link'));
 await emit('chat-a','archive-card','',{room_type:'direct',action:'send',msgtype:'card',text:undefined,card:archiveCard});
 await wait(()=>completed('chat-a','archive-card'));
 await emit('chat-a','archive-news','',{room_type:'direct',action:'send',msgtype:'news',text:undefined,news:archiveNews});
 await wait(()=>completed('chat-a','archive-news'));
 const turnMessages = trace().filter(frame => ['turn/start', 'turn/steer'].includes(frame.method)).flatMap(frame => turnInput(frame).trigger_messages);
 const groupTurns = await executions(groupRoom);
 const ignoredGroup = new Set(['group-all', 'group-plain']);
 const history = await messages('chat-a');
 assert((await messages(groupRoom)).some(message => message.msgid === 'group-all' && !Object.hasOwn(message, 'mention_all')));
 assert(!groupTurns.some(task => ignoredGroup.has(task.message)));
 assert(!turnMessages.some(message => ignoredGroup.has(message.msgid)));
 assert.deepEqual(turnMessages.find(message => message.msgid === 'group-me').mention_ids, ['account-a']);
 assert.equal(history.find(message => message.msgid === 'image-direct').image.width, 300);
 assert(!turnMessages.some(message => message.msgid === 'image-direct'));
 for (const [id, msgtype, field, expected] of [
   ['archive-link', 'link', 'link', archiveLink],
   ['archive-card', 'card', 'card', archiveCard],
   ['archive-news', 'news', 'news', archiveNews],
 ]) {
   const stored = history.find(message => message.msgid === id);
   const delivered = turnMessages.find(message => message.msgid === id);
   assert.equal(stored.msgtype, msgtype);
   assert(!('action' in stored));
   assert.deepEqual(stored[field], expected);
   assert(!Object.hasOwn(stored, 'text'));
   assert.equal(delivered.msgtype, msgtype);
   assert(!('action' in delivered));
   assert.deepEqual(delivered[field], expected);
   assert(!Object.hasOwn(delivered, 'text'));
 }
 assert(turnMessages.every(message => !Object.hasOwn(message, 'trigger_reason') && !Object.hasOwn(message, 'mention_all')));
 assert(groupTurns.some(e => e.message === 'group-me' && e.status === 'completed'));
 check('chat dispatches explicit mentions, archives standalone images and ignores legacy @all');
 assert.equal((await room(groupRoom)).settings.trigger.proactive.enabled, false);
 await configure(groupRoom, { trigger: { chat: { enabled: true }, proactive: { enabled: true }, regex: { enabled: false, pattern: '' }, self: { enabled: false, pattern: '' } } });
 await expectSilent('proactive-quiet', group, groupRoom);
 const beforeReply = sentToGroup().length;
 await emit(groupRoom, 'proactive-reply', 'anyone know this?', group);
 await wait(() => completed(groupRoom, 'proactive-reply'));
 assert.deepEqual(sentToGroup().slice(beforeReply).map(x => x.text.content), ['MCP reply proactive-reply']);
 await emit(groupRoom, 'proactive-mention', '@account-a please check', { ...group, mention_ids: ['account-a'] });
 await wait(() => completed(groupRoom, 'proactive-mention'));
 await emit(groupRoom, 'proactive-hold', 'hold-agent', group);
 await wait(() => completed(groupRoom, 'proactive-hold', 'running'));
 await sendFixture(home, channel, { input: [
  { msgtime: Date.now(), msgid: 'proactive-steer-plain', from: 'alice', roomid: groupRoom, msgtype: 'text', text: { content: 'side chatter' }, ...group },
  { msgtime: Date.now(), msgid: 'proactive-steer-mention', from: 'bob', roomid: groupRoom, msgtype: 'text', text: { content: 'release-agent' }, ...group, mention_ids: ['account-a'] },
 ] });
 await wait(async () => await completed(groupRoom, 'proactive-hold') && await completed(groupRoom, 'proactive-steer-plain') && await completed(groupRoom, 'proactive-steer-mention'));
 const proactiveFrames = trace();
 const groupID = (await room(groupRoom)).id;
 const initialPolicy = proactiveFrames.find(frame => frame.method === 'thread/start' && frame.params.cwd.endsWith(groupID) &&
   frame.params.developerInstructions.includes('proactive: true'));
 assert(initialPolicy);
 const proactiveTurnMsgs = proactiveFrames.filter(frame => ['turn/start', 'turn/steer'].includes(frame.method)).flatMap(frame => turnInput(frame).trigger_messages);
 assert.equal(proactiveTurnMsgs.find(m => m.msgid === 'proactive-quiet').proactive, true);
 assert.equal(proactiveTurnMsgs.find(m => m.msgid === 'proactive-reply').proactive, true);
 assert(!Object.hasOwn(proactiveTurnMsgs.find(m => m.msgid === 'proactive-mention'), 'proactive'));
 const proactiveSteer = turnInput(proactiveFrames.find(frame => frame.method === 'turn/steer' && frame.params.input[0].text.includes('proactive-steer-mention')));
 assert.deepEqual(proactiveSteer.trigger_messages.map(m => [m.msgid, Boolean(m.proactive)]), [['proactive-steer-plain', true], ['proactive-steer-mention', false]]);
 const beforeProactiveFilter = (await executions(groupRoom)).length;
 await emit(groupRoom, 'proactive-self', 'my own message', { ...group, from:'account-a' });
 await emit(groupRoom, 'proactive-historical', 'old group message', { ...group, msgtime:Date.now()-1200000 });
 await pause(200);
 assert.equal((await executions(groupRoom)).length, beforeProactiveFilter);
 await configure(groupRoom, { trigger: { chat: { enabled: true }, proactive: { enabled: false }, regex: { enabled: false, pattern: '' }, self: { enabled: false, pattern: '' } } });
 await emit(groupRoom, 'proactive-off', 'should not trigger', group);
 await pause(200);
 assert.equal((await executions(groupRoom)).length, beforeProactiveFilter);
 check('proactive mode injects instructions, marks unaddressed group turns and steers as proactive, preserves @ mentions and filters, and stops after disabling');
 await configure(groupRoom,{trigger:{chat:{enabled:true},regex:{enabled:true,pattern:'.*'},self:{enabled:false,pattern:''}}});
}

async function checkDelivery(a) {
 const denied = await tool('messages_send', sendArgs('not-a-room', 'no'));
 check('unknown target Room is rejected before channel work', denied.result.isError);
 await emit('chat-a', 'send-linked', 'send linked');
 await wait(() => completed('chat-a', 'send-linked'));
 const direct = receipt(await tool('messages_send', sendArgs(a.id, 'direct reply')));
 check('messages_send passes the target conversation and text without reply metadata',
   direct.status === 'sent' && sent().some(x => x.roomid === 'chat-a' && x.text.content === 'direct reply' && !('reply_to' in x)));
 const count = sent().length;
 const result = receipt(await tool('messages_send', sendArgs(a.id, 'uncertain platform')));
 assert.equal(result.status, 'unknown');
 assert.equal(sent().length, count + 1);
 assert(!(await messages('chat-a')).some(x => x.text?.content === 'uncertain platform'));
 assert(!('source' in direct) && !('result' in direct) && !('confirmation' in direct));
 assert.equal(direct.id,sent().find(r=>r.text?.content==='direct reply').request_id);
 assert.equal(result.id,sent().at(-1).request_id);
 const activityLog = fs.readFileSync(path.join(home, 'logs', 'aicat.log'), 'utf8').split('\n');
 check('uncertain delivery is logged once without a retry or Room history entry',
   activityLog.filter(l => l.includes('room message not confirmed') && l.includes('request=' + result.id)).length === 1);
 const binding = 'room_id=' + a.id + ' conversation=chat-a';
 assert(!activityLog.some(l => l.includes('message=send-linked')));
 assert(activityLog.some(l => l.includes(binding) && l.includes('request=' + direct.id)));
 check('only delivery receipts log the Room and conversation for successful turns');
 assert.equal((await tool('messages_send',sendArgs(a.id,'no'),false)).httpStatus,401);
 assert((await tool('messages_send',{text:'missing target'})).result.isError);check('MCP authentication and required target are enforced');
}

async function checkRestart(a, b, p, before) {
 await configure('profile-room',{prompt:'PERSISTED_ACCOUNT_PROFILE'});
 const nextAddress = '127.0.0.1:' + await port();
 await rpc('SetListener', nextAddress);
 assert.equal((await rpc('State')).gateway.addr, '127.0.0.1:' + p);
 await emit('profile-room', 'before-listener-restart');
 await wait(() => completed('profile-room', 'before-listener-restart'));
 assert(sent().some(x => x.text.content === 'MCP reply before-listener-restart'));
 const sentBeforeRestart = sent().length;
 await stop();
 const savedB = roomRecord(home, b.id);
 const previousThread = savedB.runtime.threadId;
 preview = await start(cliFixture?.env);
 await wait(async()=> (await rpc('State')).messageChannels[key].phase === 'connected');
 check('restart restores account defaults without triggering or replacing explicit Room settings',(await room('profile-room')).settings.prompt==='PERSISTED_ACCOUNT_PROFILE');
 check('restart retains Room settings and history, discards tasks, and never resends', (await messages('chat-a')).length === before && (await executions('chat-a')).length === 0 && (await room(groupRoom)).settings.prompt === 'UPDATED_ROOM_PROMPT' && sent().length === sentBeforeRestart);
 check('MCP-selected model survives restart', (await room('model-room')).settings.model==='fixture/room-b');
 assert.equal((await rpc('State')).gateway.addr, nextAddress);
 base = 'http://' + nextAddress;
 const beforeResume = trace().length;
 await emit(groupRoom, 'resume-current-context');
 await wait(() => completed(groupRoom, 'resume-current-context'));
 assert(sent().some(x => x.text.content === 'MCP reply resume-current-context'));
 check('Agent MCP replies use the running gateway before and after applying a saved port on restart');
 await emit(groupRoom, 'resume-follow');
 await wait(() => completed(groupRoom, 'resume-follow'));
 const resumed = trace().slice(beforeResume);
 const fresh = resumed.find(frame => frame.method === 'thread/start' && frame.params.cwd.endsWith(b.id));
 assert(fresh.params.developerInstructions.includes('UPDATED_ROOM_PROMPT'));
 const turns = resumed.filter(frame => frame.method === 'turn/start');
 const { threadId } = turns[0].params;
 assert.notEqual(threadId, previousThread);
 assert.equal(turns[1].params.threadId, threadId);
 assert.deepEqual(contexts(threadId, resumed), [{seat:'B'}]);
 check('changed instructions start a new thread with current Room context once');
 await stop();
 preview = await start(cliFixture?.env);
 await wait(async()=> (await rpc('State')).messageChannels[key].phase === 'connected');
 const beforeSecondResume = trace().length;
 await emit(groupRoom, 'resume-saved-context');
 await wait(() => completed(groupRoom, 'resume-saved-context'));
 const secondResume = trace().slice(beforeSecondResume);
 assert(secondResume.some(frame => frame.method === 'thread/resume' && frame.params.threadId === threadId));
 assert.deepEqual(contexts(threadId, secondResume), []);
 check('a resumed thread keeps its saved context without a duplicate user item');
}

(async()=>{try{
 const p=await port();base='http://127.0.0.1:'+p;
 await installRoomChannel(p);
 await sendFixture(home,channel,{presentations:[{roomid:'chat-a',name:'Room A'},{roomid:groupRoom,name:'Room B',kind:'group'},{roomid:'presentation-only',name:'unused'}]});
 await emit('chat-a','seed-a');await emit(groupRoom,'seed-b');const a=await room('chat-a'),b=await room(groupRoom);assert.notEqual(a.id,b.id);
 assert.equal(a.room.name,'Room A');
 assert.equal(b.room.name,'Room B');
 assert(!(await list()).some(item=>item.conversation==='presentation-only'));
 check('Room profiles are fetched only for conversations with messages');
 check('channels submit through installed package and Room acknowledgement while automatic processing is off',(await messages('chat-a')).length===1&&(await executions('chat-a')).length===0&&(await executions(groupRoom)).length===0);
 if(cliFixture) {await checkRealRoomAgents();report.passed=true;return;}

 const profiles = {
   'member-a': {name:'同名成员',avatar:'https://example.com/alice.jpg'},
   'member-b': {name:'同名成员',avatar:'https://example.com/bob.jpg'},
   'member-no-avatar': {name:'暂无头像',avatar:''},
 };
 await sendFixture(home, channel,{presentation:{roomid:groupRoom,name:'Room B',kind:'group',members:profiles}});
 await emit(groupRoom,'profile-load','load',{from:'new-member'});
 const details = receipt(await tool('rooms_get',{room_id:b.id}));
 assert.deepEqual(details,{id:b.id,name:'Room B',channel,kind:'group',avatar:'',members:[
   {id:'member-a',...profiles['member-a']},
   {id:'member-b',...profiles['member-b']},
   {id:'member-no-avatar',name:'暂无头像'},
 ]});
 for (const sender of ['member-a','member-b']) {
   await emit(groupRoom,'profile-'+sender,'我的头像链接是什么？',{from:sender});
   const latest = (await messages(groupRoom)).at(-1);
   assert.equal(receipt(await tool('rooms_get',{room_id:b.id})).members.find(m=>m.id===latest.from).avatar,profiles[sender].avatar);
 }
 assert.equal(details.members.find(m=>m.id==='member-no-avatar').avatar,undefined);
 assert.equal(details.members.find(m=>m.id==='missing-member'),undefined);
 assert.deepEqual(receipt(await tool('rooms_get',{room_id:a.id})).members,[]);
 check('Room details expose member profiles by message sender ID, distinguish missing avatars and profiles, and omit internal settings');
 await sendFixture(home, channel,{presentation:{roomid:groupRoom,name:'Room B',kind:'group',members:{...profiles,'member-a':{...profiles['member-a'],avatar:'https://example.com/alice-new.jpg'}}}});
 await emit(groupRoom,'profile-refresh','refresh',{from:'new-member'});
 assert.equal(receipt(await tool('rooms_get',{room_id:b.id})).members.find(m=>m.id==='member-a').avatar,'https://example.com/alice-new.jpg');
 for (const id of ['f'.repeat(64),'../outside','']) {
   const result = await tool('rooms_get',{room_id:id});
   assert(result.error || result.result?.isError,JSON.stringify(result));
 }
 assert.equal((await tool('rooms_get',{room_id:b.id},false)).httpStatus,401);
 check('Room details read refreshed channel profiles and reject unknown, invalid and unauthenticated requests');

 if (process.argv[4] === 'details-live') {
   report.coverage = 'Real Codex model discovers Room MCP tools with unchanged production instructions; real host and fixture channel, no external chat delivery.';
   await configure(groupRoom,{automatic:true,model:'fixture/room-b'});
   await emit(groupRoom,'capture-instructions','seed',{room_type:'group'});
   await wait(()=>completed(groupRoom,'capture-instructions'));
   await configure(groupRoom,{automatic:false});
   const thread = trace().find(frame => frame.method === 'thread/start' && frame.params.cwd.endsWith(b.id)).params;
   await require('./fixtures/room-details-live.cjs').checkRoomDetails({
     base,home,root,room:b,thread,checks:report.checks,
     emit:message => sendFixture(home,channel,{message:{...message,roomid:groupRoom,msgtime:Date.now()}}),
   });
   report.passed = true;
   return;
 }

 const historyRoom = 'long-history';
 const historyBatch = Array.from({length:3}, (_, i) => ({
   msgid:'history-'+i, roomid:historyRoom, from:'peer', msgtype:'text', msgtime:Date.now()-1200000,
   text:{content:String(i).repeat(9000)},
 }));
 await sendFixture(home, channel,{input:historyBatch});
 const historyTail = await rpc('ListRoomMessages',(await room(historyRoom)).id,2);
 assert.deepEqual(historyTail.map(item => [item.msgid,item.text.content]),
   historyBatch.slice(-2).map(item => [item.msgid,item.text.content]));
 assert.equal((await executions(historyRoom)).length,0);
 check('large historical messages read back in order across storage blocks and never dispatch an Agent');
 await configure('chat-a',{automatic:true,model:'fixture/room-a',prompt:'ROOM_PROMPT_A',context:{seat:'3'}});await configure(groupRoom,{automatic:true,model:'fixture/room-b',prompt:'ROOM_PROMPT_B'});
 assert.deepEqual((await rpc('ListRoomModels',a.id)).map(x=>x.model),['fixture/room-a','fixture/room-b','fixture/bad-model','fixture/rerouted']);
 check('listing Room models reads aicat providers without starting Codex',trace().length===0);
 const channelMetadata={room_type:'direct',local_id:'db-local',server_id:'db-server',sequence:'42',content_type:9,flag:2,tolist:['account-a'],mention_status:'parsed'};
 const messageData={mention_ids:['account-a'],sender_identity:{authority:'1970325000000000',subject:'fixture'}};
 await emit('chat-a','reply-a','reply-a',{...channelMetadata,...messageData});await emit(groupRoom,'reply-b','reply-b',{room_type:'group'});await wait(async()=> await completed('chat-a','reply-a')&&await completed(groupRoom,'reply-b'));
 let turnA=trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='reply-a'),turnB=trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='reply-b');
 const inputA = turnInput(turnA), inputB = turnInput(turnB);
 const initialFrames = trace();
 const initFor = room => initialFrames.find(frame => frame.method === 'thread/start' &&
   frame.params.developerInstructions.split('\n')[0] === 'roomid: ' + room.id);
 assert.equal(initFor(a).params.model, 'fixture/room-a');
 assert.equal(initFor(b).params.model, 'fixture/room-b');
 for (const [target, kind, own, other] of [[a,'direct','SCENE_DIRECT','SCENE_GROUP'],[b,'group','SCENE_GROUP','SCENE_DIRECT']]) {
   const prompt = initFor(target).params.developerInstructions;
   assert(prompt.includes('room_type: '+kind) && prompt.includes(own) && !prompt.includes(other));
   assert(prompt.endsWith(target === a ? 'ROOM_PROMPT_A' : 'ROOM_PROMPT_B'));
 }
 check('only the matching plugin scene accompanies the custom Room prompt');
 const headerPrefix = 'mcp_servers.aicat.http_headers.';
 for (const target of [a,b]) {
   const config = initFor(target).params.config;
   assert.deepEqual(Object.keys(config).filter(k=>k.startsWith(headerPrefix)).sort(),
     [headerPrefix+'Authorization',headerPrefix+'X-Aicat-Room']);
   assert.equal(config[headerPrefix+'X-Aicat-Room'],target.id);
   assert.match(config[headerPrefix+'Authorization'],/^Bearer .+/);
 }
 assert.notEqual(initFor(a).params.config[headerPrefix+'Authorization'],initFor(b).params.config[headerPrefix+'Authorization']);
 const indexA = initialFrames.findIndex(frame => frame.method === 'turn/start' && frame.params.threadId === turnA.params.threadId);
 assert.deepEqual(contexts(turnA.params.threadId, initialFrames.slice(0, indexA)), [{ seat: '3' }]);
 assert.deepEqual(contexts(turnB.params.threadId, initialFrames), []);
 assert.deepEqual(Object.keys(inputA), ['trigger_messages']);
 assert.deepEqual(Object.keys(inputB), ['trigger_messages']);
 check('threads receive separate Room tokens and business context, and turns carry only messages',
   !('dynamicTools' in turnA.params) && trace().some(x => x.method === 'mcp_tool_call' && x.name === 'messages_send'));
 const firstTrigger=inputA.trigger_messages[0],storedTrigger=(await messages('chat-a')).find(m=>m.msgid==='reply-a');
 assert.equal(storedTrigger.roomid, 'chat-a');
 for(const key of Object.keys(channelMetadata)){assert(!Object.hasOwn(storedTrigger,key),key);assert(!Object.hasOwn(firstTrigger,key),key);}
 for(const [key,value] of Object.entries(messageData))assert.deepEqual(firstTrigger[key],value);
 assert.deepEqual(storedTrigger.sender_identity,firstTrigger.sender_identity);
 assert(!Object.hasOwn(inputB.trigger_messages[0],'sender_identity'));
 check('channel sender identity reaches model input and history unchanged; absent identity stays absent');
 assert.deepEqual(firstTrigger.text,{content:'reply-a'});
 check('turn/start receives normalized message content and history excludes platform-private metadata');
 const storedA = roomRecord(home, a.id);
 check('Room settings and thread survive in the catalog without exposing the thread in message history',
   storedA.id === a.id && storedA.settings.automatic && storedA.runtime.threadId &&
   !JSON.stringify(await messages('chat-a')).includes(storedA.runtime.threadId));
 const configFile=path.join(home,'aicat.yaml'),globalConfig=JSON.parse(execFileSync(path.join(path.dirname(binary),'channel-host/bun'),['-e','console.log(JSON.stringify(Bun.YAML.parse(await Bun.file(process.argv.at(-1)).text())))',configFile],{encoding:'utf8'}));
 const initialPrompt = initFor(b).params.developerInstructions;
 let lastThread = turnB.params.threadId;
 const updatePrompts = async (prompts, msg) => {
   fs.writeFileSync(configFile, JSON.stringify({...globalConfig, prompts}));
   const offset = trace().length;
   await emit(groupRoom, msg);
   await wait(() => completed(groupRoom, msg));
   const frames = trace().slice(offset);
   const turn = frames.find(frame => frame.method === 'turn/start' && frame.params.clientUserMessageId === msg);
   assert.notEqual(turn.params.threadId, lastThread);
   lastThread = turn.params.threadId;
   assert(!frames.some(frame => frame.method === 'thread/inject_items' && frame.params.items.some(i => i.role === 'developer')));
   return frames.find(frame => frame.method === 'thread/start' && frame.params.cwd.endsWith(b.id)).params.developerInstructions;
 };
 const custom = await updatePrompts({reply:'CUSTOM_REPLY',proactive:'INACTIVE'}, 'custom-prompt');
 assert(custom.includes('\nCUSTOM_REPLY\n') && !custom.includes('INACTIVE'));
 assert.equal(custom.slice(custom.indexOf('\nroom_type:')), initialPrompt.slice(initialPrompt.indexOf('\nroom_type:')));
 assert.equal(await updatePrompts(undefined, 'restore-prompt'), initialPrompt);
 check('Room prompt edits and rollback take effect next turn without accumulating old instructions');
 globalConfig.roomDefaults={agent:'codex',automatic:false,prompt:'GLOBAL_PROFILE',context:{global:'profile'}};fs.writeFileSync(configFile,JSON.stringify(globalConfig));
 await emit('profile-room','profile-seed');const profileRoom=await room('profile-room');
 await configure('profile-room',{automatic:true});
 assert.equal((await room('profile-room')).settings.prompt,'GLOBAL_PROFILE');
 globalConfig.roomDefaults.prompt='GLOBAL_PROFILE_UPDATED';fs.writeFileSync(configFile,JSON.stringify(globalConfig));
 assert.equal((await room('profile-room')).settings.prompt,'GLOBAL_PROFILE_UPDATED');
 await rpc('UpdateAccountTriggers',key,'direct',{agent:'codex',model:'fixture/room-b',prompt:'ACCOUNT_PROFILE',context:{scope:'private'}});
 const accountOffset=trace().length;
 await emit('profile-room','account-profile');
 await wait(()=>completed('profile-room','account-profile'));
 const accountFrames=trace().slice(accountOffset);
 const startProfile=accountFrames.find(f=>f.method==='thread/start' && f.params.cwd.endsWith(profileRoom.id));
 assert.equal(startProfile.params.model,'fixture/room-b');
 assert(startProfile.params.developerInstructions.endsWith('ACCOUNT_PROFILE'));
 const profileTurn=accountFrames.find(f=>f.method==='turn/start' && f.params.clientUserMessageId==='account-profile');
 assert.deepEqual(contexts(profileTurn.params.threadId,accountFrames),[{scope:'private'}]);
 assert.equal((await room('chat-a')).settings.model,'fixture/room-a');
 assert.equal((await room('chat-a')).settings.prompt,'ROOM_PROMPT_A');
 assert.equal((await room(groupRoom)).settings.prompt,'ROOM_PROMPT_B');
 check('account defaults reach the next direct turn without replacing Room overrides or group settings');
 globalConfig.roomDefaults={agent:'codex',automatic:false};fs.writeFileSync(configFile,JSON.stringify(globalConfig));
 fs.writeFileSync(path.join(root,'codex-gates.json'),JSON.stringify(['config-held']));
 await emit('chat-a','config-held');await wait(()=>completed('chat-a','config-held','running'));
 await configure('chat-a',{model:'fixture/room-b',prompt:'ROOM_PROMPT_CHANGED'});await emit('chat-a','config-follow');await pause(150);
 assert(!(trace().some(x=>x.method==='turn/steer'&&x.params.input[0].text.includes('config-follow'))));
 fs.writeFileSync(path.join(root,'codex-gates.json'),'[]');await wait(async()=> await completed('chat-a','config-held')&&await completed('chat-a','config-follow'));
 check('configuration changes do not steer the old turn; the subsequent task uses its new model',trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='config-held').params.model==='fixture/room-a'&&trace().find(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='config-follow').params.model==='fixture/room-b');
 await emit('model-room','model-seed');
 await configure('model-room',{automatic:true,model:'fixture/room-a',prompt:'MODEL_PROMPT',context:{keep:'value'}});
 const modelRoom = await room('model-room');
 const currentHeaders = {'X-Aicat-Room':modelRoom.id,'X-Aicat-Channel':channel,'X-Aicat-Account-Id':modelRoom.accountId};
 const beforeModelErrors = JSON.stringify(roomRecord(home,modelRoom.id));
 for (const [args,headers] of [
   [{model:'fixture/room-b'},{}],
   [{model:'fixture/room-b'},{...currentHeaders,'X-Aicat-Account-Id':''}],
   [{model:'fixture/room-b'},{...currentHeaders,'X-Aicat-Account-Id':'wrong-bot'}],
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
 assert(sent().some(row=>row.text.content==='已切换，下一条消息开始使用 fixture/room-b'));
 assert((await messages('model-room')).some(row=>row.msgid==='model-switch'));
 assert.deepEqual(contexts(modelFollowTurn.params.threadId),[{keep:'value'}]);
 await emit('model-room','model-same','switch-model:fixture/room-b');await wait(()=>completed('model-room','model-same'));
 await emit('model-room','model-same-follow');await wait(()=>completed('model-room','model-same-follow'));
 assert.equal(trace().find(frame=>frame.method==='turn/start'&&frame.params.clientUserMessageId==='model-same-follow').params.threadId,modelFollowTurn.params.threadId);
 check('Agent discovers models and switches its own Room through MCP; confirmation stays on the old model, next message waits for a new-model thread, and repeating the same switch reuses that thread');
 await emit('chat-a','steer-held','hold-agent');
 await wait(()=>completed('chat-a','steer-held','running'));
 await sendFixture(home, channel, { input: [
   { msgtime: Date.now(), msgid: 'steer-peer', from: 'peer', roomid: 'chat-a', msgtype: 'text', text: { content: 'first in batch' } },
   { msgtime: Date.now(), msgid: 'steer-follow', from: 'peer', roomid: 'chat-a', msgtype: 'text', text: { content: 'release-agent' }, ...channelMetadata, room_type: undefined },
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
 const fromCaller = (msgid, subject) => ({ msgid, msgtime: Date.now(), roomid: 'profile-room', room_type: 'direct', from: 'peer',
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
 await configure('chat-a',{model:''});
 assert.equal((await room('chat-a')).settings.model,'fixture/room-a');
 await assert.rejects(rpc('SetAgentDefaultModel','codex',''));
 assert.equal((await room('chat-a')).settings.model,'fixture/room-a');
 await emit('chat-a','default-model');await wait(()=>completed('chat-a','default-model'));
 check('The stored default survives an invalid selection and reaches the actual turn',trace().some(x=>x.method==='turn/start'&&x.params.clientUserMessageId==='default-model'&&x.params.model==='fixture/room-a'));
 await rpc('SetAgentDefaultModel','codex','fixture/room-a');
 await configure('chat-a',{model:'fixture/room-a'});
 await checkInboundStorage(a, storedTrigger);
 await checkDispatchRules(a);
 await checkDelivery(a);
 await configure(groupRoom,{model:'fixture/bad-model'});await emit(groupRoom,'model-error');await wait(()=>completed(groupRoom,'model-error','failed'));await configure(groupRoom,{model:'fixture/rerouted'});await emit(groupRoom,'rerouted');await wait(()=>completed(groupRoom,'rerouted'));check('an unavailable model fails visibly while a Codex model reroute still completes the turn',!sent().some(x=>x.text.content==='MCP reply model-error')&&sent().some(x=>x.text.content==='MCP reply rerouted'));
 await configure(groupRoom,{model:'fixture/room-b',context:{seat:'B'}});await emit(groupRoom,'snap-1','first hand state',{context_key:'hand-one',summary:'第一局状态'});await wait(()=>completed(groupRoom,'snap-1'));await emit(groupRoom,'snap-new-hand','updated hand state',{context_key:'hand-one',summary:'第一局新状态'});await wait(()=>completed(groupRoom,'snap-new-hand'));
  check('replies to business messages reach the channel without internal context keys',sent().some(x=>x.text.content==='MCP reply snap-1')&&sent().some(x=>x.text.content==='MCP reply snap-new-hand')&&sent().every(x=>!x.context_key));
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
 globalConfig.roomDefaults.prompt='PROFILE_UPDATED_DURING_DRAFT';fs.writeFileSync(configFile,JSON.stringify(globalConfig));
 await settingsDialog.getByRole('button', { name: '保存', exact: true }).click();
 await wait(async () => (await room('profile-room')).settings.context.draft === 'Profile room draft');
 assert.equal((await room('profile-room')).settings.prompt, 'PROFILE_UPDATED_DURING_DRAFT');
 globalConfig.roomDefaults.prompt='PROFILE_AFTER_DRAFT_SAVE';fs.writeFileSync(configFile,JSON.stringify(globalConfig));
 assert.equal((await room('profile-room')).settings.prompt, 'PROFILE_AFTER_DRAFT_SAVE');
 await page.screenshot({ path: path.join(root, 'profile-draft.png'), fullPage: true });
 check('saving an unrelated Room draft preserves the latest inherited profile and does not pin the old prompt', errors.length === 0);
 const before = (await messages('chat-a')).length;
 await checkRestart(a, b, p, before);
 await checkRoomAgents();
 await rpc('SetExtensionEnabled',key,false);assert((await tool('messages_send',sendArgs(a.id,'off'))).result.isError);await rpc('UninstallExtension',channel);check('disabled or uninstalled channel rejects sending and retains Room history',(await messages('chat-a')).length===before);
 await rpc('InstallExtension',channel);({id:key}=await rpc('ConfigureMessageChannel',channel,{accountId:'',secret:'',values:{accountId:'account-b'}}));await rpc('SetExtensionEnabled',key,true);await wait(async()=> (await rpc('State')).messageChannels[key].phase==='connected');await emit('chat-a','account-b-seed');const isolated=(await list()).filter(x=>x.conversation==='chat-a'&&x.channel===channel);check('same conversation under another account creates isolated Room with safe defaults',isolated.length===2&&isolated.some(x=>x.id!==a.id&&!x.settings.automatic));const old=await tool('messages_send',sendArgs(a.id,'old'));check('old account task cannot send into another account Room',old.result.isError);
 await rpc('SetExtensionEnabled',key,false);await rpc('InstallChannelPackage',{...descriptor('room-channel'),version:'1.0.1'});
 check('an installed third-party channel updates to a separately versioned NPM package without changing Room history',(await rpc('State')).extensions.find(x=>x.id===channel).installedVersion==='1.0.1'&&rows(path.join(home,'rooms',a.id,'context/messages.log')).length===before);
 report.passed=true;
 }catch(e){report.error=e.stack;if(page){report.failureBody=await page.locator('body').innerText().catch(()=> '');await page.screenshot({path:path.join(root,'failure.png'),fullPage:true}).catch(()=>{});}throw e;}finally{await stop();if(cliFixture)await new Promise(r=>cliFixture.server.close(r));if(browser)await browser.close();if(server)await new Promise(r=>server.close(r));fs.writeFileSync(path.join(root,'report.json'),JSON.stringify(report,null,2),{mode:0o600});console.log(JSON.stringify({passed:report.passed,checks:report.checks.length,root}));}})().catch(e=>{console.error(e);process.exitCode=1;});
