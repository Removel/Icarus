import subprocess
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]


def test_upload_and_replace_use_multipart_and_read_back_content():
    program = """
    import assert from 'node:assert/strict';
    import { writeKnowledge } from './server/memory-knowledge.mjs';
    const id = '019b6fc0-0000-7000-8000-000000000005';
    const memory = { id, kind:'knowledge', status:'active', tier:'long', source:'manual' };
    const create = {
      filename:'指南.md', content:'# First\\r\\n正文\\n', title:'指南', description:'摘要',
      importance:0.7, source_trust:0.9,
    };
    const replace = { id, filename:'next.txt', content:'替换正文' };
    let stored = '';
    let mutations = 0;
    let failure;
    async function backend(path, body, method) {
      if (path === '/api/app/memories/batch-get') {
        assert.deepEqual(body.ids, [id]);
        return { code:0, data:{items:[{memory, detail:{memory_id:id, title:'指南',description:'摘要'}}]} };
      }
      if (path === `/api/app/knowledge/${id}/content?include_archived=false`)
        return { code:0, data:{memory_id:id, content:failure === 'mismatch' ? 'different' : stored} };
      mutations++;
      assert.ok(body instanceof FormData);
      const file = body.get('file');
      stored = await file.text();
      if (method === 'POST') {
        assert.equal(path, '/api/app/knowledge');
        assert.equal(file.name, '指南.md');
        assert.deepEqual(JSON.parse(body.get('metadata')), {
          title:'指南', description:'摘要', importance:0.7, source_trust:0.9,
          source:'manual', decay_days:null,
        });
      } else {
        assert.equal(method, 'PATCH');
        assert.equal(path, `/api/app/knowledge/${id}`);
        assert.equal(body.has('metadata'), false);
      }
      if (failure === 'lost') throw Error('connection lost');
      if (failure === 'graph') return { status:200, code:900005, error:{pg_outcome:'committed', memory_ids:[id]} };
      return { status:200, code:0, data:{memory} };
    }
    assert.equal((await writeKnowledge({...create, filename:'../unsafe.md'}, backend)).data.outcome,'rejected');
    assert.equal((await writeKnowledge({...create, document_path:'internal'}, backend)).data.outcome,'rejected');
    assert.equal((await writeKnowledge({...create, content:'星'.repeat(65536)}, backend)).data.outcome,'rejected');
    assert.equal(mutations, 0);
    assert.deepEqual((await writeKnowledge(create, backend)).data, {outcome:'saved',status:'active',id});
    assert.equal(stored, create.content);
    assert.deepEqual((await writeKnowledge(replace, backend)).data, {outcome:'saved',status:'active',id});
    assert.equal(stored, replace.content);
    failure = 'mismatch';
    assert.equal((await writeKnowledge(replace, backend)).data.outcome,'unverified');
    failure = 'graph';
    assert.equal((await writeKnowledge(create, backend)).data.id,id);
    failure = 'lost';
    assert.equal((await writeKnowledge(replace, backend)).data.outcome,'unknown');
    assert.equal(mutations,5);
    """
    subprocess.run(["node", "--input-type=module", "-e", program], cwd=ROOT, check=True)
