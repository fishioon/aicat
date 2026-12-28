const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');

exports.checkRoomDetails = async ({base, home, root, room, thread, emit, checks}) => {
  const {developerInstructions: instructions, config} = thread;
  const token = config['mcp_servers.aicat.http_headers.Authorization'].replace(/^Bearer /, '');
  assert.equal(config['mcp_servers.aicat.http_headers.X-Aicat-Room'],room.id);
  const calls = [];
  const relay = http.createServer(async (req, res) => {
    try {
      const chunks = [];
      for await (const chunk of req) chunks.push(chunk);
      const body = Buffer.concat(chunks);
      const request = body.length ? JSON.parse(body.toString()) : null;
      const headers = {'Content-Type':'application/json',Accept:'application/json, text/event-stream',Authorization:req.headers.authorization,'X-Aicat-Room':room.id};
      if (req.headers['mcp-session-id']) headers['Mcp-Session-Id'] = req.headers['mcp-session-id'];
      const response = await fetch(base + '/mcp', {
        method: req.method, body: body.length ? body : undefined,
        headers,
      });
      const text = await response.text();
      calls.push({request,status:response.status,response:text});
      const respHeaders = {'Content-Type':response.headers.get('content-type') || 'application/json'};
      if (response.headers.get('mcp-session-id')) respHeaders['Mcp-Session-Id'] = response.headers.get('mcp-session-id');
      res.writeHead(response.status, respHeaders);
      res.end(text);
    } catch (error) {
      res.writeHead(500); res.end(String(error));
    }
  });
  await new Promise(resolve => relay.listen(0,'127.0.0.1',resolve));
  fs.writeFileSync(path.join(root,'live-agent-instructions.txt'),instructions);
  try {
    for (const [sender,expected,other] of [
      ['member-a','https://example.com/alice-new.jpg','https://example.com/bob.jpg'],
      ['member-b','https://example.com/bob.jpg','https://example.com/alice-new.jpg'],
    ]) {
      const message = {msgid:'live-avatar-'+sender,from:sender,msgtype:'text',text:{content:'请把我在本群成员列表中公开显示的头像链接发到本群。'}};
      await emit(message);
      const start = calls.length;
      const args = ['exec','--ignore-user-config','--ephemeral','--skip-git-repo-check','--json','--sandbox','read-only',
        '-C',path.join(home,'rooms',room.id),
        '-c','developer_instructions='+JSON.stringify(instructions),
        '-c','approval_policy="never"',
        '-c','mcp_servers.aicat.url='+JSON.stringify('http://127.0.0.1:'+relay.address().port+'/mcp'),
        '-c','mcp_servers.aicat.bearer_token_env_var="AICAT_MCP_TOKEN"',
        '-c','mcp_servers.aicat.default_tools_approval_mode="approve"',
        '-c','mcp_servers.aicat.required=true','-'];
      const out = fs.openSync(path.join(root,sender+'-agent.jsonl'),'w');
      const err = fs.openSync(path.join(root,sender+'-agent.stderr'),'w');
      try {
        const child = spawn(process.env.AICAT_LIVE_CODEX || 'codex',args,{
          env:{...process.env,...require('../lib/cli-env.cjs').gitEnv,AICAT_MCP_TOKEN:token},
          stdio:['pipe',out,err],
        });
        child.stdin.end(JSON.stringify({trigger_messages:[message]}));
        const timer = setTimeout(() => child.kill('SIGTERM'),180000);
        try {
          const code = await new Promise((resolve,reject) => { child.once('error',reject); child.once('exit',resolve); });
          assert.equal(code,0,'live Codex did not complete');
        } finally { clearTimeout(timer); }
      } finally { fs.closeSync(out); fs.closeSync(err); }
      const invoked = calls.slice(start).filter(c => c.request?.method === 'tools/call');
      assert(invoked.some(({request:{params:p}}) => p.name === 'rooms_get' && (p.arguments?.room_id ?? room.id) === room.id),'Agent did not discover rooms_get');
      const replies = invoked.filter(c => c.request.params.name === 'messages_send');
      assert(!replies.some(c => c.request.params.arguments.text?.includes(other)),'Agent confused two members with the same name');
      assert(replies.some(c => {
        const args = c.request.params.arguments;
        const result = JSON.parse(c.response).result;
        return (args.target_room_id ?? room.id) === room.id && args.text?.includes(expected) &&
          result?.structuredContent?.status === 'sent' && !result.isError;
      }),'Host did not confirm delivery of the correct avatar');
      checks.push('Live Codex discovers rooms_get and sends '+sender+' avatar with unchanged Room instructions');
    }
  } finally {
    fs.writeFileSync(path.join(root,'live-mcp.json'),JSON.stringify(calls,null,2));
    await new Promise(resolve => relay.close(resolve));
  }
};
