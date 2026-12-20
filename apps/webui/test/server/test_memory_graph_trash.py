import subprocess
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]


def run_node(program):
    subprocess.run(['node', '--input-type=module', '-e', program], cwd=ROOT, check=True)


def test_channel_browse_and_search_preserve_scope_and_private_fields():
    run_node("""
    import assert from 'node:assert/strict';
    import {readMemories, searchMemories} from './server/memories.mjs';
    const channel = '019b6fc0-0000-7000-8000-000000000001';
    const id = '019b6fc0-0000-7000-8000-000000000002';
    const item = {memory:{id, kind:'knowledge', tier:'long', source:'manual', status:'active',
       embedding:[123], updated_at:'2026-12-18T07:00:00Z', use_count:2},
       detail:{memory_id:id,title:'出行',description:'车票',tags:['火车'],document_path:'hidden'}};
    const params = new URLSearchParams({channel,kind:'knowledge',page:'2'});
    const page = await readMemories(params, async path => {
      assert.equal(path, `/api/app/channels/${channel}/memories?status=active&page=2&limit=20&kind=knowledge`);
      return {code:0, data:{items:[item],total:21}};
    });
    assert.equal(page.data.total,21);
    assert.equal(page.data.items[0].updatedAt,item.memory.updated_at);
    assert.deepEqual(page.data.items[0].tags,['火车']);
    assert.doesNotMatch(JSON.stringify(page), /embedding|hidden/);
    params.delete('page');
    const result = await searchMemories(params,{query:'车票'},async (path,body) => {
      assert.equal(body.channel_id,channel); assert.deepEqual(body.kinds,['knowledge']);
      return {code:0,data:{items:[item]}};
    });
    assert.equal(result.data.items[0].id,id);
    const entities = new URLSearchParams({channel, view:'attribute'});
    const filtered = await searchMemories(entities,{query:'出行'},async (path,body) => {
      assert.deepEqual(body.kinds,['entity']);
      assert.equal(body.entity_view, 'attribute');
      return {code:0,data:{items:[{memory:{...item.memory, kind:'entity'},
         detail:{memory_id:id,node_type:'attribute',attr_key:'出行方式',attr_value:'火车'}}]}};
    });
    assert.equal(filtered.data.items[0].title, '出行方式');
    params.set('channel','bad');
    assert.equal((await readMemories(params, () => assert.fail())).status,400);
    assert.equal((await searchMemories(params,{query:'x'},()=>assert.fail())).status,400);
    """)


def test_relations_are_direct_labeled_and_resolved_lazily():
    run_node("""
    import assert from 'node:assert/strict';
    import { readMemoryDetail } from './server/memory-details.mjs';
    const key = n => '019b6fc0-0000-7000-8000-00000000000' + n;
    const id=key(1),peer=key(2),topic=key(3);
    const record = (id,content) => ({memory:{id,kind:'event',tier:'short',status:'active',source:'manual'},detail:{memory_id:id,content}});
    const data = await readMemoryDetail(new URLSearchParams({id,section:'connections',status:'active'}),async (path,body)=>{
      if(path.startsWith('/api/domain/channels?')){
        assert.deepEqual(new URL(path,'http://localhost').searchParams.getAll('ids'),[topic,key(6)]);
        return {code:0,data:{items:[{id:topic,name:'行程',status:'active'}]}};
      }
      assert.equal(path,'/api/app/memories/batch-get');
      if(!body.include_links)return {code:0,data:{items:[record(peer,'海边')]}};
      return {code:0,data:{items:[{...record(id,'路线'),links:[
         {id:key(4),from_kind:'memory',from_ref:id,to_kind:'channel',to_ref:topic,category:'membership',status:'active'},
         {id:key(7),from_kind:'memory',from_ref:id,to_kind:'channel',to_ref:key(6),category:'membership',status:'active'},
         {id:key(5),from_kind:'memory',from_ref:peer,to_kind:'memory',to_ref:id,category:'related',status:'active',description:'交通'}
      ]}]}};
    });
    assert.equal(data.code,0);
    assert.deepEqual(data.data.topics,[{id:topic,name:'行程'},{id:key(6),name:null}]);
    assert.equal(data.data.related[0].label,'海边');
    assert.equal(data.data.related[0].direction,'in');
    assert.equal(data.data.related[0].category,'related');
    """)


def test_graph_queries_project_real_node_and_edge_fields_without_fallback():
    run_node("""
    import assert from 'node:assert/strict';
    import { readMemoryDetail } from './server/memory-details.mjs';
    const id = '019b6fc0-0000-7000-8000-000000000001';
    const peer = '019b6fc0-0000-7000-8000-000000000002';
    const edge = '019b6fc0-0000-7000-8000-000000000003';
    const params = new URLSearchParams({ section:'graph', id, category:'membership', direction:'out', depth:'2' });
    const result = await readMemoryDetail(params, async (path, body) => {
      assert.equal(path, '/api/app/memories/search/links');
      assert.deepEqual(body, { anchor_kind:'memory', anchor_id:id, categories:['membership'], direction:'out', depth:2, limit:50 });
      return { code:0, data:{ anchor_id:id, anchor_kind:'memory', truncated:true,
        neighbors:[{ kind:'channel', depth:1, channel:{ id:peer, name:'Port', status:'active', source_ref:'private' } }],
        edges:[{ id:edge, from_kind:'memory', from_ref:id, to_kind:'channel', to_ref:peer,
                 category:'membership', status:'active', description:'Sailing', source_ref:'private' }],
      }};
    });
    assert.equal(result.data.truncated, true);
    assert.deepEqual(result.data.nodes[1], { kind:'channel', id:peer, label:'Port', depth:1, status:'active' });
    assert.deepEqual(result.data.edges, [{ id:edge, from:'memory:'+id, to:'channel:'+peer, category:'membership', description:'Sailing' }]);
    const evolution = new URLSearchParams({ section:'evolution', id, direction:'backward', status:'archived' });
    const node = (key, status, depth) => ({ depth, memory:{ id:key, kind:'event', status, tier:'short', source:'manual', embedding:[1] },
      detail:{ memory_id:key, content:'Event', document_path:'private' } });
    const chain = await readMemoryDetail(evolution, async (path, body) => {
      assert.equal(path, '/api/app/memories/search/evolution');
      assert.deepEqual(body, { memory_id:id, direction:'backward', max_depth:1, include_archived:true });
      return { code:0, data:{root_id:id, truncated:false, nodes:[node(id,'archived',0), node(peer,'active',-1)],
        edges:[{ id:edge, from_ref:peer, to_ref:id, description:'Earlier' }] } };
    });
    assert.equal(chain.data.nodes[1].depth, -1);
    assert.equal(chain.data.edges[0].from, 'memory:'+peer);
    assert.ok(!JSON.stringify(chain).includes('embedding') && !JSON.stringify(chain).includes('private'));
    assert.equal((await readMemoryDetail(params, async () => ({ code:900002, status:200 }))).code, 900002);
    params.set('depth', '4');
    assert.equal((await readMemoryDetail(params, async () => assert.fail('invalid query went upstream'))).status, 400);
    """)


def test_trash_metadata_soft_delete_cascade_and_restore_readback():
    run_node("""
    import assert from 'node:assert/strict';
    import { readTrash, changeMemoryLifecycle } from './server/memory-trash.mjs';
    const id = '019b6fc0-0000-7000-8000-000000000001';
    const peer = '019b6fc0-0000-7000-8000-000000000002';
    const edge = '019b6fc0-0000-7000-8000-000000000003';
    const info = { id, kind:'knowledge', source:'manual', tier:'long' };
    const metadata = { ...info, status:'deleted', embedding:[1] };
    const response = {code:0, status:200, data:{items:[metadata], total:1}};
    const listing = '/api/domain/memories?status=deleted&page=2&limit=20';
    const start = { kind:'memory-lifecycle', id };
    const restore = { ...start, action:'restore', page:'2' };
    const remove = { ...start, action:'delete' };
    const page = await readTrash(new URLSearchParams({status:'deleted',page:'2'}), async (path) => {
      assert.equal(path, listing);
      return response;
    });
    assert.deepEqual(page.data.items, [info]);
    let writes = 0;
    const deleted = await changeMemoryLifecycle(remove, async (path, body, method) => {
      assert.equal(path, '/api/app/memories/'+id);
      assert.equal(method, 'DELETE');
      assert.equal(body, undefined);
      writes++;
      return { code:0, status:200, data:{ deleted_ids:[id], cascaded_link_ids:[edge],
        broken_evolution_links:[{ id:edge, from_ref:id, to_ref:peer, description:'Evolution' }] } };
    });
    assert.deepEqual(deleted.data, { id, outcome:'saved', cascaded:[edge], broken:[{ id:edge, from:id, to:peer, description:'Evolution' }] });
    const active = { ...info, status:'active' };
    const restored = await changeMemoryLifecycle(restore, async (path, body, method) => {
      if (path === listing) return response;
      if (path === '/api/app/memories/batch-get') {
        assert.deepEqual(body.ids, [id]);
        return { code:0, data:{ items:[{ memory:active, detail:{ memory_id:id, title:'Manual', description:'Summary' } }] } };
      }
      writes++;
      assert.equal(path, '/api/app/knowledge/'+id);
      assert.equal(method, 'PATCH');
      assert.deepEqual(body, { status:'active' });
      return { code:0, data:{ memory:active } };
    });
    assert.equal(restored.data.outcome, 'saved');
    assert.equal((await changeMemoryLifecycle(restore, async (path) => {
      assert.equal(path, listing);
      return { code:0, data:{ items:[], total:0 } };
    })).data.outcome, 'rejected');
    assert.equal((await changeMemoryLifecycle(remove, async () => {
      writes++;
      throw new Error('response lost');
    })).data.outcome, 'unknown');
    assert.equal((await changeMemoryLifecycle(remove, async () => {
      writes++;
      return { code:900005, status:200, error:{ pg_outcome:'committed' } };
    })).data.outcome, 'graph');
    assert.equal(writes, 4);
    """)
