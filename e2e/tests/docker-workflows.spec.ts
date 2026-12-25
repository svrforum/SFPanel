import { test, expect, type BrowserContext } from '@playwright/test'
import { moreAction } from './helpers'

async function fixture(context: BrowserContext) {
 await context.addInitScript(()=>{sessionStorage.setItem('token','docker-fixture'); localStorage.setItem('sfpanel_language','en')})
 const state={holdUp:false,releaseUp:null as (() => void) | null,holdAlpha:false,releaseAlpha:null as (() => void) | null,pruned:false,requests:[] as {path:string;method:string;body:string|null}[],errors:[] as string[]};
 const projects=['alpha','beta'].map(name=>({name,compose_file:'compose.yaml',path:'/opt/stacks/'+name,has_env:true,service_count:1,running_count:1,real_status:'running'}));
 const cs=[{Id:'bad-api',Names:['/unhealthy-api'],Image:'nginx:latest',State:'running',Status:'Up 1 hour (unhealthy)',Ports:[{PrivatePort:80,PublicPort:8080,Type:'tcp'}],Created:1750000000,Labels:{'com.docker.compose.project':'alpha','com.docker.compose.service':'app'}}, {Id:'stopped-worker',Names:['/stopped-worker'],Image:'alpine:3.20',State:'exited',Status:'Exited (0) 1 hour ago',Ports:[],Created:1750000000,Labels:{}}];
 await context.routeWebSocket(/\/ws\//, ws=>{});
 await context.route('**/api/v1/**',async route=>{
  const req=route.request(), url=new URL(req.url()),p=url.pathname.replace('/api/v1','');
  state.requests.push({path:p,method:req.method(),body:req.postData()});
  let data: unknown={};
  if(p==='/auth/setup-status') data={setup_required:false};
  else if(p==='/auth/ws-ticket') data={ticket:'review'};
  else if(p==='/cluster/status') data={enabled:false};
  else if(p==='/cluster/nodes') data=[];
  else if(p==='/system/overview') data={version:'review'};
  else if(p==='/docker/compose') data=projects;
  else if(/^\/docker\/compose\/(alpha|beta)$/.test(p)) {
    const name=p.split('/').at(-1);
    if(name==='alpha' && state.holdAlpha) await new Promise<void>(r=>state.releaseAlpha=r);
    data={project:projects.find(x=>x.name===name),yaml:`services:\n  ${name}:\n    image: ${name}:latest\n`};
  }
  else if(p.endsWith('/services')) data=[{name:'app',container_id:'bad-api',image:'nginx:latest',state:'running',status:'Up 1 hour (unhealthy)',ports:'8080:80'}];
  else if(p.endsWith('/env')) data={content:'EXAMPLE=true'};
  else if(p.endsWith('/diff')) data={summary:{added:0,modified:0,removed:0},by_category:{}};
  else if(p.endsWith('/up-stream')) { if(state.holdUp) await new Promise<void>(r=>state.releaseUp=r); await route.fulfill({contentType:'text/event-stream',body:'data: {"phase":"complete","line":"Deployed"}\n\n'}); return }
  else if(p.endsWith('/validate')) data={valid:!req.postData()?.includes('INVALID'),message:'Invalid editor YAML'};
  else if(p.endsWith('/rollback')) data={has_rollback:false};
  else if(p==='/docker/containers') data=cs;
  else if(p.includes('/stats/batch')||p.endsWith('/metrics')||p.endsWith('/events')) data=[];
  else if(p==='/docker/images') data=state.pruned?[]:[{Id:'sha256:1234567890abcdef',RepoTags:['nginx:latest','nginx:stable'],Size:100000000,Created:1750000000,in_use:true,used_by:['unhealthy-api']}];
  else if(p==='/docker/volumes') data=[{Name:'database-data',Driver:'local',Mountpoint:'/var/lib/docker/volumes/database-data/_data',CreatedAt:'2026-09-01T00:00:00Z',in_use:true,used_by:['unhealthy-api'],size_bytes:900000000}];
  else if(p==='/docker/networks') data=[{Id:'network-id',Name:'alpha_default',Driver:'bridge',Scope:'local',in_use:true,used_by:['unhealthy-api']}];
  else if(p.includes('/docker/prune/')) {state.pruned=true;data={deleted:1,space_reclaimed:1000}}
  else if(p.includes('check-updates')) data=[];
  else if(p.includes('/inspect')) data={id:'network-id',name:'alpha_default',driver:'bridge',scope:'local',subnet:'172.18.0.0/16',gateway:'172.18.0.1',containers:[{id:'bad-api',name:'unhealthy-api',ipv4_address:'172.18.0.2',mac_address:'02:42:ac:12:00:02'}]};
  await route.fulfill({json:{success:true,data}});
 });
 return state
}

test('stack requests cannot overwrite another stack; validation sends the draft', async ({ page, context }) => {
 const state = await fixture(context)
 state.holdAlpha = true
 await page.goto('/docker/stacks/alpha')
 await expect.poll(() => !!state.releaseAlpha).toBe(true)
 await page.getByRole('button', {name: /^beta/}).first().click()
 await page.getByRole('tab', {name:'Editor', exact:true}).click()
 await expect(page.locator('.view-lines')).toContainText('beta:')
 state.holdAlpha = false
 state.releaseAlpha?.()
 await expect(page.locator('.view-lines')).toContainText('beta:')
 await page.locator('.monaco-editor').click()
 await page.keyboard.press('Control+a')
 await page.keyboard.insertText('services: INVALID')
 await page.getByRole('button',{name:'Validate',exact:true}).click()
 await expect(page.getByText('Invalid editor YAML',{exact:true})).toBeVisible()
 expect(JSON.parse(state.requests.filter(r => r.path.endsWith('/validate')).at(-1)!.body!).yaml).toContain('INVALID')
 await page.getByRole('button',{name:/^alpha/}).first().click()
 await page.getByRole('button',{name:/^beta/}).first().click()
 await expect(page.locator('.view-lines')).toContainText('INVALID')
 expect(state.requests.filter(r => r.method === 'PUT')).toHaveLength(0)
})

// A YAML editor has the editor's own features. monaco-editor 0.56 stopped
// loading them with the JSON service's contribution, so they came only once a
// JSON, CSS or HTML file was open: no find, folding, comments or context menu.
test('the compose editor has the editor features: find opens', async ({ page, context }) => {
 await fixture(context)
 await page.goto('/docker/stacks/alpha')
 await page.getByRole('tab', {name:'Editor', exact:true}).click()
 await expect(page.locator('.view-lines')).toContainText('alpha:')
 await page.locator('.monaco-editor').click()
 await page.keyboard.press('Control+f')
 await expect(page.locator('.monaco-editor .find-widget.visible')).toBeVisible()
})

test('stop preserves containers; teardown requires a separate confirmation', async ({ page, context }) => {
 const state = await fixture(context)
 await page.goto('/docker/stacks/alpha')
 await page.getByRole('button',{name:'Stop',exact:true}).last().click()
 // Stopping asks first, as it does on the containers screen.
 await expect(page.getByRole('dialog')).toContainText('Stop stack alpha')
 expect(state.requests.some(r => r.path.endsWith('/alpha/stop'))).toBe(false)
 await page.getByRole('dialog').getByRole('button',{name:'Stop stack',exact:true}).click()
 await expect.poll(() => state.requests.some(r => r.path.endsWith('/alpha/stop'))).toBe(true)
 expect(state.requests.some(r => r.path.endsWith('/down'))).toBe(false)
 await page.getByRole('button',{name:'Remove containers (Down)',exact:true}).click()
 await expect(page.getByRole('alertdialog').or(page.getByRole('dialog')).last()).toContainText('Volumes and Compose files are preserved')
 expect(state.requests.some(r => r.path.endsWith('/down'))).toBe(false)
})

test('a stack opens a terminal in its folder', async ({ page, context }) => {
  await fixture(context); await page.goto('/docker/stacks/alpha')
  await expect(page.getByRole('link', { name: 'Open a terminal here' })).toHaveAttribute('href', '/terminal?dir=%2Fopt%2Fstacks%2Falpha')
})

for (const width of [390, 1440]) {
 test(`Docker resources stay usable at ${width}px`, async ({ page, context }) => {
  await fixture(context)
  await page.setViewportSize({width,height:1000})
  for (const menu of ['stacks','containers','images','volumes','networks']) {
   await page.goto(`/docker/${menu}`)
   await expect(page.getByRole('navigation', {name:'Docker'}).getByRole('link',{name:'Containers'})).toBeVisible()
   if(menu === 'containers') {
    await expect(page.locator('main').getByText('Unhealthy',{exact:true}).filter({visible:true}).first()).toBeVisible()
    await page.getByRole('button',{name:/Batch/}).click()
    await expect(page.getByRole('checkbox').first()).toBeVisible()
   }
   if(menu === 'images') {
    await expect(page.getByRole('button',{name:'Pull Image',exact:true})).toBeVisible()
    await expect(page.locator('main').getByText(/nginx:stable/).filter({visible:true}).first()).toBeVisible()
   }
   if(['images','volumes','networks'].includes(menu)) {
    await expect(page.locator('main').getByRole('link',{name:'unhealthy-api'}).filter({visible:true}).first()).toBeVisible()
    await page.getByRole('searchbox',{name:menu === 'images' ? 'Search names, tags or containers' : 'Search names or containers'}).fill('no-match')
    await expect(page.getByText('No resources match these filters.')).toBeVisible()
   }
   expect(await page.locator('main').evaluate(el=>el.scrollWidth-el.clientWidth)).toBeLessThanOrEqual(1)
  }
 })
}

test('global cleanup refreshes the active list and shows per-resource results', async ({ page, context }) => {
 const state = await fixture(context)
 await page.goto('/docker/images')
 await expect(page.locator('main').getByText(/nginx:latest/).filter({visible:true}).first()).toBeVisible()
 await moreAction(page,'Clean up all')
 await page.getByRole('dialog').getByRole('button',{name:/Prune/}).click()
 await page.getByRole('dialog').last().getByRole('button',{name:'Prune Selected',exact:true}).click()
 await expect.poll(() => state.pruned).toBe(true)
 await expect(page.getByRole('dialog')).toContainText('Images: 1')
 await expect(page.locator('main').getByText(/nginx:latest/)).toHaveCount(0)
})

test('network endpoints link to containers and offer connect/disconnect', async ({page,context}) => {
 const state = await fixture(context)
 await page.goto('/docker/networks')
 await page.getByRole('button',{name:'Inspect',exact:true}).last().click()
 const dialog = page.getByRole('dialog')
 await expect(dialog.getByRole('link',{name:'unhealthy-api'})).toHaveAttribute('href','/docker/containers?container=bad-api')
 await dialog.getByRole('combobox',{name:'Connect container'}).selectOption('stopped-worker')
 await dialog.getByRole('button',{name:'Connect container'}).click()
 await expect.poll(() => state.requests.some(r=>r.path === '/docker/networks/network-id/connect' && r.body?.includes('stopped-worker'))).toBe(true)
 await dialog.getByRole('button',{name:'Disconnect',exact:true}).click()
 await expect(page.getByRole('dialog').last()).toContainText('may interrupt')
})

test('mobile shell sends control keys, resizes, and reconnects explicitly', async ({page,context}) => {
 await fixture(context)
 await page.setViewportSize({width:390,height:850})
 const messages: string[] = []
 let sockets = 0
 let disconnect: (() => void) | undefined
 await context.routeWebSocket(/\/ws\/docker\/containers\/.*\/exec/, ws => {
  sockets++
  disconnect = () => ws.close()
  ws.onMessage(message => messages.push(String(message)))
 })
 await page.goto('/docker/containers')
 await page.getByRole('button',{name:'Terminal',exact:true}).filter({visible:true}).first().click()
 await expect(page.getByRole('button',{name:'Ctrl+C',exact:true})).toBeEnabled()
 await page.getByRole('button',{name:'Ctrl+C',exact:true}).click()
 await expect.poll(()=>messages.includes('\x03')).toBe(true)
 await page.getByRole('button',{name:'Tab',exact:true}).click()
 await expect.poll(()=>messages.includes('\t')).toBe(true)
 await page.getByRole('button',{name:'Expand',exact:true}).click()
 await expect(page.locator('[data-shell-expanded="true"]')).toBeVisible()
 expect(await page.locator('[data-shell-expanded="true"]').evaluate(el=>el.getBoundingClientRect().height)).toBeGreaterThan(700)
 disconnect?.()
 await expect(page.getByRole('button',{name:'Reconnect',exact:true})).toBeVisible()
 const count = sockets
 await page.waitForTimeout(200)
 expect(sockets).toBe(count)
 await page.getByRole('button',{name:'Reconnect',exact:true}).click()
 await expect.poll(()=>sockets).toBe(count+1)
})

// The first stack list loads in the background, as every later one does, and
// it used to leave the list loading for good: Refresh stayed disabled and a
// server without stacks never said so.
test('the first stack list finishes loading: an empty one says so and Refresh works', async ({page,context}) => {
 await fixture(context)
 await page.route('**/api/v1/docker/compose', route=>route.fulfill({json:{success:true,data:[]}}))
 await page.goto('/docker/stacks')
 await expect(page.getByText('No stacks found').filter({visible:true})).toBeVisible()
 await expect(page.getByRole('button',{name:'Refresh',exact:true})).toBeEnabled()
})

test('failed refresh retains the last successful resource list', async ({page,context}) => {
 await fixture(context)
 await page.goto('/docker/images')
 await expect(page.getByText(/nginx:stable/).filter({visible:true})).toBeVisible()
 await page.route('**/api/v1/docker/images', route=>route.fulfill({status:503,json:{success:false,error:{message:'Docker unavailable'}}}))
 await page.getByRole('button',{name:'Refresh',exact:true}).click()
 await expect(page.getByText(/nginx:stable/).filter({visible:true})).toBeVisible()
 await expect(page.getByText(/Docker unavailable/).first()).toBeVisible()
 await expect(page.getByRole('button',{name:'Retry',exact:true}).first()).toBeVisible()
})


// docker stop ends a container that does not answer SIGTERM with 137. It was
// counted, coloured and listed first like one that had failed.
for (const width of [390, 1440]) {
 test(`a container somebody stopped does not need attention at ${width}px`, async ({page,context}) => {
  await fixture(context)
  await page.setViewportSize({width,height:900})
  const status = 'Exited (137) 1 hour ago'
  const row = (name: string, extra: object) => ({Id:name,Names:['/'+name],Image:'nginx:latest',State:'exited',Status:status,Ports:[],Created:1750000000,Labels:{},...extra})
  await page.route('**/api/v1/docker/containers', route=>route.fulfill({json:{success:true,data:[
   row('was-stopped',{stop_requested:true}), row('has-failed',{}), row('rests',{stop_requested:true,Labels:{'com.docker.compose.project':'quiet'}}),
  ]}}))
  await page.route('**/api/v1/docker/compose/alpha/services', route=>route.fulfill({json:{success:true,data:[
   {name:'was-stopped',container_id:'was-stopped',image:'nginx:latest',state:'exited',status,ports:'',stop_requested:true},
   {name:'has-failed',container_id:'has-failed',image:'nginx:latest',state:'exited',status,ports:''},
  ]}}))
  const badges = page.locator('main').getByTitle(status).filter({visible:true})

  await page.goto('/docker/containers')
  await expect(page.getByRole('button',{name:/^Needs attention/})).toHaveText('Needs attention1')
  // The one that failed first, and the stack at rest left closed.
  await expect(badges).toHaveCount(2)
  await expect(badges.nth(0)).toHaveClass(/text-destructive/)
  await expect(badges.nth(1)).toHaveClass(/text-muted-foreground/)
  await page.getByText('was-stopped',{exact:true}).filter({visible:true}).click()
  await expect(page.getByRole('dialog').getByTitle(status)).toHaveClass(/text-muted-foreground/)
  await page.keyboard.press('Escape')
  await page.getByRole('button',{name:/^Needs attention/}).click()
  await expect(badges).toHaveCount(1)
  await expect(page.getByText('has-failed',{exact:true}).filter({visible:true})).toBeVisible()

  await page.goto('/docker/stacks/alpha')
  await expect(badges).toHaveCount(2)
  await expect(badges.nth(0)).toHaveClass(/text-muted-foreground/)
  await expect(badges.nth(1)).toHaveClass(/text-destructive/)
 })
}

// A taken port leaves a container as compose made it. It was shown like one
// that nobody has started yet.
for (const width of [390, 1440]) {
 test(`a container that could not be started needs attention at ${width}px`, async ({page,context}) => {
  await fixture(context)
  await page.setViewportSize({width,height:900})
  const row = (name: string, extra: object) => ({Id:name,Names:['/'+name],Image:'nginx:latest',State:'created',Status:'Created',Ports:[],Created:1750000000,Labels:{},...extra})
  const again = {State:'exited',Status:'Exited (128) 7 days ago'}
  await page.route('**/api/v1/docker/containers', route=>route.fulfill({json:{success:true,data:[
   row('waits',{}), row('port-taken',{start_failed:true}), row('port-taken-again',{...again,start_failed:true}),
  ]}}))
  await page.route('**/api/v1/docker/compose/alpha/services', route=>route.fulfill({json:{success:true,data:[
   {name:'port-taken',container_id:'port-taken',image:'nginx:latest',state:'created',status:'Created',ports:'',start_failed:true},
   {name:'waits',container_id:'waits',image:'nginx:latest',state:'created',status:'Created',ports:''},
  ]}}))
  const failed = page.getByText('Could not start',{exact:true}).filter({visible:true})
  const waiting = page.getByText('Created',{exact:true}).and(page.getByTitle('Created')).filter({visible:true})

  await page.goto('/docker/containers')
  await expect(page.getByRole('button',{name:/^Needs attention/})).toHaveText('Needs attention2')
  await expect(failed).toHaveCount(2)
  for (const badge of await failed.all()) {
   await expect(badge).toHaveClass(/text-destructive/)
   // The table cuts what is wider than its column, and these are its longest words.
   expect(await badge.evaluate((el) => (el.closest('td')?.getBoundingClientRect().right ?? Infinity) - el.getBoundingClientRect().right)).toBeGreaterThanOrEqual(0)
  }
  await expect(waiting).toHaveClass(/text-muted-foreground/)
  await page.getByText('port-taken',{exact:true}).filter({visible:true}).click()
  await expect(page.getByRole('dialog').getByText('Could not start',{exact:true})).toBeVisible()

  await page.goto('/docker/stacks/alpha')
  await expect(failed).toHaveCount(1)
  await expect(failed).toHaveClass(/text-destructive/)
  await expect(waiting).toHaveClass(/text-muted-foreground/)
  expect(await page.locator('main').evaluate((main) => main.scrollWidth <= main.clientWidth)).toBeTruthy()
 })
}

// A deploy pulls images for minutes. Its output is the shared dialog now: it
// is set aside, followed to another page, and its marked lines keep their tone.
test('a stack deploy is set aside, followed from another page, and read when it ends', async ({page,context}) => {
 const state = await fixture(context)
 state.holdUp = true
 await page.goto('/docker/stacks/beta')
 await page.getByRole('tab',{name:'Editor',exact:true}).click()
 await expect(page.locator('.view-lines')).toContainText('beta:')
 await page.getByRole('button',{name:'Deploy',exact:true}).click()
 await page.getByRole('dialog').getByRole('button',{name:'Save and deploy',exact:true}).click()
 const dialog = page.getByRole('dialog')
 await expect(dialog).toContainText('Operation in progress')
 await expect(dialog).toHaveCount(1)
 await dialog.getByRole('button',{name:'Set aside'}).click()
 await expect(dialog).toHaveCount(0)
 const chip = page.locator('[data-output-tray]')
 await expect(chip).toContainText('Operation in progress')
 await page.getByRole('navigation',{name:'Main menu'}).getByRole('link',{name:'Logs'}).click()
 await expect(page).toHaveURL(/\/logs/)
 state.releaseUp?.()
 await expect(chip).toContainText('Operation completed')
 await chip.click()
 await expect(dialog.locator('pre span.text-success')).toHaveText('✅ Deployed')
})

test('deployment previews unchanged configuration, then validates before saving and starting', async ({page,context}) => {
 const state = await fixture(context)
 await page.goto('/docker/stacks/beta')
 await page.getByRole('tab',{name:'Editor',exact:true}).click()
 await expect(page.locator('.view-lines')).toContainText('beta:')
 await page.getByRole('button',{name:'Deploy',exact:true}).click()
 await expect(page.getByRole('dialog')).toContainText('No changes')
 expect(state.requests.some(r=>r.method === 'PUT')).toBe(false)
 await page.getByRole('dialog').getByRole('button',{name:'Save and deploy',exact:true}).click()
 await expect.poll(()=>state.requests.some(r=>r.path.endsWith('/up-stream'))).toBe(true)
 const validate = state.requests.findIndex(r=>r.path.endsWith('/validate'))
 const save = state.requests.findIndex(r=>r.method === 'PUT')
 const deploy = state.requests.findIndex(r=>r.path.endsWith('/up-stream'))
 expect(validate).toBeGreaterThan(-1)
 expect(save).toBeGreaterThan(validate)
 expect(deploy).toBeGreaterThan(save)
})

// The new-stack dialog named /opt/stacks, the default, whatever
// server.stacks_path said. With no stack yet to read the folder off, the
// node's overview says it; a node too old to say leaves the setting named.
for (const [node, overview, hint] of [
  ['a node that sends the folder', { version: 'review', stacks_path: '/srv/stacks' }, 'Path: /srv/stacks/web'],
  ['an older node', { version: 'review' }, 'Created as the web folder in the server.stacks_path folder (/opt/stacks by default).'],
] as const) {
  test(`a first stack's folder is named from the node's setting: ${node}`, async ({ page, context }) => {
    await fixture(context)
    await page.route('**/api/v1/docker/compose', route => route.fulfill({ json: { success: true, data: [] } }))
    await page.route('**/api/v1/system/overview**', route => route.fulfill({ json: { success: true, data: overview } }))
    await page.goto('/docker/stacks?new=1')
    const dialog = page.getByRole('dialog', { name: 'New Stack' })
    await dialog.getByLabel('Stack Name').fill('web')
    await expect(dialog.locator('#project-name-hint')).toContainText(hint)
  })
}

// A pull used to hold its dialog open — it could not even be closed — for as
// long as the registry took. It is the shell's one long task now.
test('an image pull closes its dialog, is set aside, and logs one line per step a layer reaches', async ({page,context}) => {
 await fixture(context)
 let release: (() => void) | null = null
 await page.route('**/api/v1/docker/images/pull', async route => {
  await new Promise<void>(r => { release = r })
  const ev = (o: object) => 'data: ' + JSON.stringify(o) + '\n\n'
  await route.fulfill({contentType:'text/event-stream', body:
   ev({status:'Pulling from library/redis'}) +
   ev({id:'abc123',status:'Downloading',progress:'[=>   ] 1MB/9MB'}) +
   ev({id:'abc123',status:'Downloading',progress:'[===> ] 6MB/9MB'}) +
   ev({id:'abc123',status:'Pull complete'}) +
   ev({status:'Status: Downloaded newer image for redis:7'}) +
   ev({status:'complete',image:'redis:7'})})
 })
 await page.goto('/docker/images')
 await page.getByRole('button',{name:'Pull Image',exact:true}).first().click()
 const form = page.getByRole('dialog')
 await form.getByRole('combobox').or(form.getByRole('textbox')).first().fill('redis:7')
 await form.getByRole('button',{name:'Pull',exact:true}).click()
 const dialog = page.getByRole('dialog')
 await expect(dialog).toContainText('Pull image: redis:7')
 await expect(dialog).toContainText('Operation in progress')
 await dialog.getByRole('button',{name:'Set aside'}).click()
 await expect(dialog).toHaveCount(0)
 const chip = page.locator('[data-output-tray]')
 await expect(chip).toContainText('Pull image: redis:7')
 await page.getByRole('navigation',{name:'Main menu'}).getByRole('link',{name:'Logs'}).click()
 await expect(page).toHaveURL(/\/logs/)
 await expect.poll(() => release !== null).toBe(true)
 release!()
 await expect(chip).toContainText('Operation completed')
 await chip.click()
 const log = dialog.locator('pre')
 await expect(log).toContainText('[abc123] Pull complete')
 expect(((await log.textContent()) ?? '').match(/\[abc123\] Downloading/g)).toHaveLength(1)
})

// Docker answers a pull with 200 and says how it went in the stream. One that
// ran out of space, and one whose stream just stopped, were both "pulled
// successfully".
for (const [name, tail, says] of [
 ['fails', 'data: {"error":"no space left on device"}\n\n', 'no space left on device'],
 ['is cut off', '', 'The connection was lost'],
] as const) {
 test(`an image pull that ${name} is not a success`, async ({page,context}) => {
  await fixture(context)
  await page.route('**/api/v1/docker/images/pull', route => route.fulfill({contentType:'text/event-stream', body: 'data: {"status":"Pulling from library/redis"}\n\n' + tail}))
  await page.goto('/docker/images')
  await page.getByRole('button',{name:'Pull Image',exact:true}).first().click()
  const form = page.getByRole('dialog')
  await form.getByRole('combobox').or(form.getByRole('textbox')).first().fill('redis:7')
  await form.getByRole('button',{name:'Pull',exact:true}).click()
  await expect(page.getByRole('dialog')).toContainText('Operation failed')
  await expect(page.locator('[data-sonner-toast]')).toContainText(says)
  await expect(page.getByText(/pulled successfully/)).toHaveCount(0)
 })
}
