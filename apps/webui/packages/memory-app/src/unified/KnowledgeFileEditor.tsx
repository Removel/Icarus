import { useRef, useState } from 'react';
import { Sheet, useUnsavedChanges } from '@icarus/ui';
import KnowledgeMarkdown from './KnowledgeMarkdown';
import type { MemoryReader, MemoryWriter, Row } from './ServiceMemories';

const maxBytes = 64 * 1024;

export default function KnowledgeFileEditor({
  row,
  initialText,
  write,
  readDetail,
  close,
  saved,
}: {
  row?: Row;
  initialText?: string;
  write: MemoryWriter;
  readDetail: MemoryReader;
  close: () => void;
  saved: (id: string, status: Row['status']) => void;
}) {
  const [file, setFile] = useState<File>();
  const [typing, setTyping] = useState(initialText !== undefined);
  const [draft, setDraft] = useState(initialText ?? '');
  const [preview, setPreview] = useState(false);
  const filename = typing ? 'document.md' : file?.name;
  const size = typing ? new TextEncoder().encode(draft).length : (file?.size ?? 0);
  const [changed, setChanged] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [check, setCheck] = useState('');
  const [uncertain, setUncertain] = useState<{ id?: string }>();
  const pending = useRef(false);
  const submitted = useRef('');
  const guard = useUnsavedChanges(changed || busy || !!uncertain);

  async function submit(form: FormData) {
    if (pending.current || uncertain || !filename) return;
    setMessage('');
    if (!size || size > maxBytes) {
      setMessage('请选择不超过 64 KiB 的非空 UTF-8 文本文件。');
      return;
    }
    pending.current = true;
    setBusy(true);
    try {
      let content: string;
      try {
        content = typing
          ? draft
          : new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(
              await file!.arrayBuffer(),
            );
      } catch {
        setMessage('无法读取 UTF-8 文件，请转换编码后再试。');
        return;
      }
      if (!content.trim() || content.includes('\0')) {
        setMessage('正文不能为空或包含二进制内容。');
        return;
      }
      submitted.current = content;
      const result = (await write({
        kind: 'knowledge-file',
        filename,
        content,
        ...(row
          ? { id: row.id }
          : {
              title: String(form.get('title') ?? '').trim(),
              description: String(form.get('description') ?? '').trim(),
              importance: Number(form.get('importance')),
              source_trust: Number(form.get('sourceTrust')),
            }),
      })) as { outcome: string; id?: string; reason?: string };
      if (result.outcome === 'saved' && result.id) {
        guard.markSaved();
        saved(result.id, 'active');
      } else if (result.outcome === 'rejected') {
        setMessage(
          result.reason === 'embedding'
            ? '向量服务暂不可用，文件没有保存。'
            : '文件没有保存。请检查文件名、输入和写入权限。',
        );
      } else {
        setUncertain({ id: row?.id ?? result.id });
        setMessage(
          result.outcome === 'graph'
            ? '数据库已写入，但图状态未确认。请勿重复提交。'
            : '未能确认保存结果。请先核对正文，勿重复提交。',
        );
      }
    } catch {
      setUncertain({ id: row?.id });
      setMessage('未能确认保存结果。请勿重复提交。');
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }

  async function verify(id: string) {
    setCheck('');
    setBusy(true);
    try {
      const params = new URLSearchParams({ id, status: 'active', section: 'content' });
      const data = (await readDetail(params, AbortSignal.timeout(20000))) as { content?: string };
      setCheck(
        data.content === submitted.current
          ? '已读到相同正文；这不代表图同步已成功。'
          : '读到的正文不同，不能据此认定上次写入失败。',
      );
    } catch {
      setCheck('暂时无法核对，请保留文件和记录 ID。');
    } finally {
      setBusy(false);
    }
  }

  function leave() {
    if (!busy) guard.requestLeave(close);
  }

  return (
    <Sheet
      drawer
      title={initialText !== undefined ? '编辑知识正文' : row ? '替换知识文件' : '上传知识文件'}
      close={leave}
    >
      <form
        className="a-memory-editor"
        onChange={() => setChanged(true)}
        onSubmit={(event) => {
          event.preventDefault();
          void submit(new FormData(event.currentTarget));
        }}
      >
        <div className="a-memory-scroll">
          <small className="a-hint">
            支持 UTF-8 Markdown 和纯文本（最大 64 KiB），标题和摘要将用于语义检索。
          </small>
          {row ? (
            <p className="a-editor-preview">
              替换「{row.title}」的正文，原记录 ID、标题和摘要保持不变。
            </p>
          ) : (
            <>
              <label>
                标题
                <input
                  name="title"
                  required
                  maxLength={180}
                  placeholder="输入知识文档标题"
                  disabled={busy || !!uncertain}
                />
              </label>
              <label>
                摘要
                <textarea
                  name="description"
                  required
                  rows={3}
                  maxLength={4000}
                  placeholder="简述核心内容与适用场景"
                  disabled={busy || !!uncertain}
                />
              </label>
              <div className="a-field-pair">
                <label>
                  重要度
                  <input
                    name="importance"
                    aria-label="重要度"
                    type="number"
                    min="0"
                    max="1"
                    step="any"
                    required
                    defaultValue="0.5"
                    disabled={busy || !!uncertain}
                  />
                </label>
                <label>
                  来源可信度
                  <input
                    name="sourceTrust"
                    aria-label="来源可信度"
                    type="number"
                    min="0"
                    max="1"
                    step="any"
                    required
                    defaultValue="1"
                    disabled={busy || !!uncertain}
                  />
                </label>
              </div>
            </>
          )}
          {initialText === undefined && (
            <div className="kb-mode" role="group" aria-label="正文来源">
              <button
                type="button"
                disabled={busy || !!uncertain}
                aria-pressed={!typing}
                onClick={() => setTyping(false)}
              >
                选择文件
              </button>
              <button
                type="button"
                disabled={busy || !!uncertain}
                aria-pressed={typing}
                onClick={() => setTyping(true)}
              >
                直接输入
              </button>
            </div>
          )}
          <label hidden={typing} style={typing ? { display: 'none' } : undefined}>
            文件
            <input
              className="a-file-input"
              type="file"
              accept=".md,.markdown,.txt"
              required={!typing}
              disabled={typing || busy || !!uncertain}
              onChange={(event) => setFile(event.target.files?.[0])}
            />
          </label>
          {typing && (
            <div className="kb-compose">
              <div className="kb-compose-head">
                <span>文档正文</span>
                <small>{(size / 1024).toFixed(1)} / 64 KiB</small>
                <button type="button" className="a-secondary" onClick={() => setPreview(!preview)}>
                  {preview ? '继续编辑' : '预览'}
                </button>
              </div>
              {preview ? (
                <KnowledgeMarkdown text={draft} />
              ) : (
                <textarea
                  rows={12}
                  aria-label="文档正文"
                  placeholder="直接输入或粘贴 Markdown 和纯文本…"
                  disabled={busy || !!uncertain}
                  value={draft}
                  onChange={(e) => setDraft(e.target.value)}
                />
              )}
            </div>
          )}
          {message && <p role="alert">{message}</p>}
          {uncertain?.id && (
            <small className="a-hint">
              记录 ID：<code className="a-mono-id">{uncertain.id}</code>
            </small>
          )}
          {uncertain && !uncertain.id && <small className="a-hint">请按标题搜索并核对正文。</small>}
          {check && <p role="status">{check}</p>}
        </div>
        <footer className="a-memory-actions">
          <button type="button" className="a-secondary" onClick={leave} disabled={busy}>
            关闭
          </button>
          {uncertain?.id && (
            <button
              type="button"
              className="a-secondary"
              disabled={busy}
              onClick={() => void verify(uncertain.id!)}
            >
              核对正文
            </button>
          )}
          <button
            type="submit"
            className="a-primary"
            disabled={busy || !!uncertain || !filename || (typing && !draft.trim())}
          >
            {busy ? '处理中…' : initialText !== undefined ? '保存正文' : row ? '确认替换' : '上传'}
          </button>
        </footer>
      </form>
      {guard.confirming && (
        <Sheet title="放弃未保存的修改？" close={guard.keepEditing}>
          <p>关闭后将丢弃本地草稿，已发出的请求不会撤销。</p>
          <div className="a-discard-actions">
            <button disabled={busy} onClick={guard.discardChanges}>
              放弃
            </button>
            <button className="a-primary" onClick={guard.keepEditing}>
              继续编辑
            </button>
          </div>
        </Sheet>
      )}
    </Sheet>
  );
}
