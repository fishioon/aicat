const assert = require("node:assert/strict");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { buildTarball } = require("./_helpers.cjs");

async function accounts({home, root, rpc, wait, check, page, shot}) {
  const id="fixture-accounts";
  const {file}=buildTarball(root,id,{
    "package.json":JSON.stringify({name:"@fixture/accounts",version:"1.0.0",type:"module",
      aicat:{id,channel_id:"fixture",api:4,entry:"index.mjs",fields:[{key:"username",type:"string",required:true},{key:"password",type:"secret",required:true}]}}),
    "index.mjs":`import fs from "node:fs";
      const token=crypto.randomUUID(), auth="Bearer "+process.env.AICAT_TOKEN;
      let user;
      const server=Bun.serve({hostname:"127.0.0.1",port:0,async fetch(req){
        const u=new URL(req.url);
        if(u.pathname==="/v1/connect"){
          const {username,password}=await req.json();
          if(req.headers.get("Authorization")!==auth||password!=="private-"+username)return new Response(null,{status:401});
          user=username;
          const accountId=username==="bob"?"platform-bob":"platform";
          const dir=process.env.AICAT_STATE_DIR+"/"+accountId;
          fs.mkdirSync(dir,{recursive:true});
          fs.writeFileSync(dir+"/account",user);
          return Response.json({channel_id:"fixture",username,name:"Accounts",account_id: accountId,token,url:user==="alice"?"/open":undefined,capabilities:[]});
        }
        if(req.headers.get("Authorization")!=="Bearer "+token)return new Response(null,{status:401});
        if(u.pathname==="/open")return Response.json({url:"https://example.org/view#"+user});
        const cursor=u.searchParams.get("cursor");
        if(cursor){await Bun.sleep(150);return Response.json({cursor,messages:[]})}
        return Response.json({cursor:"confirmed-"+user,messages:[{roomid:"same",msgid:"same",from:"peer",msgtype:"text",msgtime:1,text:{content:user}}]});
      }});
      fs.writeFileSync(process.env.AICAT_PORT_FILE,"http://127.0.0.1:"+server.port+"\\n");`,
  });
  const add=(username,password="private-"+username)=>rpc("ConfigureMessageChannel",id,{values:{username,password}});
  const enable=(key,on)=>rpc("SetExtensionEnabled",key,on);
  const state=async key=>(await rpc("State")).messageChannels[key];
  const connected=key=>wait(async()=>{const s=await state(key);return s.phase==="connected"&&s});
  const alice=id+":alice",bob=id+":bob";
  await rpc("SetPreferences",{language:"zh-Hans",theme:"light"});
  await rpc("InstallExtensionSource",{source:file});
  await assert.rejects(add(""));
  assert.equal((await add("alice")).id,alice);
  await page.locator("#nav-extensions").click();
  const selectPlugin=page.locator(`[id="extension-${id}"]`);
  await selectPlugin.click();
  await page.locator(`[id="feature-${alice}"]`).waitFor();
  assert.equal(await page.locator(`[id="extension-${alice}"]`).count(),0);
  assert.equal(await page.locator(".account-row").count(),1);
  await page.locator("#add-account").click();
  await page.locator("#channel-username").fill("bob");
  await page.locator("#channel-password").fill("private-bob");
  await page.locator("#native-channel-settings .acts button").click();
  await page.locator(`[id="feature-${bob}"]`).waitFor();
  assert.equal(await page.locator(".account-row").count(),2);
  assert.equal(await page.locator(".xd-head-top .switch").count(),0);
  await page.locator("#extensions-all").click();
  await page.locator(`[id="directory-extension-${id}"]`).waitFor();
  for(const key of [alice,bob])assert.equal(await page.locator(`[id="directory-extension-${key}"]`).count(),0);
  await selectPlugin.click();
  check("添加第二个账号后只显示一个插件，开关移至各账号行");
  await page.locator(`[id="feature-${alice}"]`).click();
  await connected(alice);
  await page.locator(`[id="feature-${bob}"]`).click();
  const a=await connected(alice),b=await connected(bob);
  assert(a.pid && b.pid && a.pid!==b.pid);
  const rooms=await wait(async()=>{const list=await rpc("ListRooms");return list.length===2&&list});
  const rid=rooms.find(r=>r.channel==="fixture" && r.username==="alice").id;
  assert.equal(new Set(rooms.map(r=>r.id)).size,2);
  const dirs=path.join(home,"state/channels",id);
  const files=fs.readdirSync(dirs).filter(name=>!name.startsWith(".")).map(key=>path.join(dirs,key));
  assert.deepEqual(files.map(d=>fs.readFileSync(path.join(d,"account"),"utf8")).sort(),["alice","bob"]);
  assert(!fs.readFileSync(path.join(home,"aicat.yaml"),"utf8").includes("private-"));
  await selectPlugin.click();
  await page.getByText("2 个账号，2 个已连接",{exact:true}).waitFor();
  await selectPlugin.locator(".ext-status-dot").waitFor();
  await page.locator('[data-account="'+alice+'"] .open-web').waitFor();
  assert.equal(await page.locator('[data-account="'+bob+'"] .open-web').count(),0);
  assert.equal(await rpc("ChannelWebURL",alice),"https://example.org/view#alice");
  await assert.rejects(rpc("ChannelWebURL",bob),/当前渠道无法打开网页/);
  check("网页入口和授权按连接账号隔离");
  await shot("accounts");
  await page.locator("#extension-menu").click();
  assert(await page.locator('[data-action="extension-menu-uninstall"]').isDisabled());
  await page.keyboard.press("Escape");
  check("同插件多账号共享程序，进程、凭据、目录和同名会话隔离");
  process.kill(a.pid,"SIGKILL");
  await wait(async()=>{const s=await state(alice);return s.phase==="connected"&&s.pid&&s.pid!==a.pid},10000);
  assert.equal((await state(bob)).pid,b.pid);
  check("单账号进程退出后独立恢复");
  const seen=[];
  const server=http.createServer(async(req,res)=>{
    if(req.url==="/v1/connect"){
      let body="";for await(const chunk of req)body+=chunk;
      return res.end(JSON.stringify({channel_id:"fixture",username:JSON.parse(body).username,name:"Remote",account_id:"platform",token:"session",capabilities:[]}));
    }
    assert.equal(req.headers.authorization,"Bearer session");
    seen.push(new URL(req.url,"http://localhost").searchParams.get("cursor"));
    res.on("close",()=>{});
  });
  await new Promise(resolve=>server.listen(0,"127.0.0.1",resolve));
  const register=(key,login="alice")=>rpc("RegisterHTTPChannel",key,"Remote","http://127.0.0.1:"+server.address().port,login,"");
  try{
    await assert.rejects(register(""),/已添加/);
    await assert.rejects(register("","alias"),/已添加/);
    assert((await add("alice","changed")).existing);
    await enable(alice,false);
    await assert.rejects(rpc("ConfigureMessageChannel",alice,{values:{password:"wrong"}}));
    await assert.rejects(register(alice));
    assert(!(await state(alice)).endpoint);
    await rpc("RemoveHTTPChannel",alice);
    const remote=(await register("")).id;
    assert.notEqual(remote,alice);
    await assert.rejects(add("alice"),/已添加/);
    await assert.rejects(add("alias"),/已添加/);
    await assert.rejects(rpc("ConfigureMessageChannel",remote,{values:{username:"alice"}}));
    await enable(remote,true);
    await wait(()=>seen.length);assert.deepEqual(seen,[null]);
    assert.equal((await rpc("ReadRoomByID",rid)).accountId,"platform");
    await enable(remote,false);
    await rpc("RemoveHTTPChannel",remote);
    assert.equal((await add("alice")).id,alice);
    await enable(alice,true);await connected(alice);
    assert.equal((await rpc("ReadRoomByID",rid)).username,"alice");
    check("托管和 HTTP 分开添加，跨接入方式和登录别名判重，保留 Room 并隔离游标");
    await enable(alice,false);await enable(bob,false);
    assert(!fs.readdirSync(dirs).some(n=>n.startsWith(".run-")));
    check("停用清理进程临时目录");
    await selectPlugin.click();
    await page.locator('[data-account="'+bob+'"] .icon-btn').click();
    await page.getByText("移除账号",{exact:true}).click();
    await page.getByRole("button",{name:"确定",exact:true}).click();
    await page.locator(`.xd-head-top [id="feature-${alice}"]`).waitFor();
    assert.equal(await page.locator(".account-row").count(),1);
    assert(!(await state(bob)));
    await shot("one-account");
    check("移除第二个账号后单账号恢复顶部开关");
  }finally{server.closeAllConnections();server.close()}
}
module.exports={fn:accounts,opts:{}};
