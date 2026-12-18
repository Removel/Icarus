import subprocess
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]


def run_node(program):
    subprocess.run(['node', '--input-type=module', '-e', program], cwd=ROOT, check=True)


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
