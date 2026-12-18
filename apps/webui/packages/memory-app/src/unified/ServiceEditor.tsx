import { useRef, useState } from 'react';
import { ChevronDown } from 'lucide-react';
import { Sheet, useUnsavedChanges } from '@icarus/ui';
import type { MemoryReader, MemoryWriter, Row } from './ServiceMemories';

export type Edit = { action: 'create'; row?: never } | { action: 'edit' | 'status'; row: Row };
type Failure = {
  outcome: 'unknown' | 'graph' | 'unverified' | 'rejected';
  id?: string;
  code?: number;
  reason?: 'embedding';
};
type Result = Failure | { outcome: 'saved'; id: string; status: Row['status'] };
const messages = {
  graph: '数据库已保存，图同步失败或尚未确认。请勿重复提交，需另行核对图状态。',
  unverified: '服务已确认写入，但回读未能核实。请勿重复提交。',
  unknown: '提交结果未知，请先核对记录，勿重复提交。',
  rejected: '未写入或已回滚，请检查输入和写入权限。',
};
const labels = { event: '事件', rule: '规则', entity: '实体', attribute: '属性' };
type Kind = keyof typeof labels;

// Object keys may be returned in a different order by JSONB.
function sameValue(left: unknown, right: unknown): boolean {
  if (left === right) return true;
  if (!left || !right || typeof left !== 'object' || typeof right !== 'object') return false;
  if (Array.isArray(left) !== Array.isArray(right)) return false;
  const target = right as Record<string, unknown>;
  const entries = Object.entries(left);
  return (
    entries.length === Object.keys(target).length &&
    entries.every(([k, v]) => Object.hasOwn(target, k) && sameValue(v, target[k]))
  );
}

export default function ServiceEditor({
  initial,
  write,
  read,
  close,
  saved,
}: {
  initial: Edit;
  write: MemoryWriter;
  read: MemoryReader;
  close: () => void;
  saved: (id: string, status: Row['status']) => void;
}) {
  const { action, row } = initial;
  const lifecycle = action === 'status';
  const status = lifecycle && row.status === 'active' ? 'archived' : 'active';
  const title = lifecycle
    ? status === 'archived'
      ? '归档记忆'
      : '恢复记忆'
    : row
      ? '编辑记忆'
      : '新增记忆';
  const [kind, setKind] = useState<Kind>(
    row?.attribute ? 'attribute' : row && row.kind !== 'knowledge' ? row.kind : 'event',
  );
  const node = kind === 'entity' || kind === 'attribute';
  const textLabel = kind === 'entity' ? '实体类型' : kind === 'attribute' ? '属性值' : '内容';
  const stringValue = typeof row?.attrValue === 'string';
  const originalText =
    row?.attribute && !stringValue
      ? (JSON.stringify(row.attrValue, null, 2) ?? '')
      : (row?.text ?? '');
  const [text, setText] = useState(originalText);
  const [name, setName] = useState(row?.title ?? '');
  const initialJson = !!row?.attribute && !stringValue;
  const [json, setJson] = useState(initialJson);
  // A displayed time_range is not a time_text and must never be patched as one.
  const original = (kind === 'event' ? row?.timeText : row?.context) ?? '';
  const [context, setContext] = useState(original);
  const [importance, setImportance] = useState('0.5');
  const [trust, setTrust] = useState('1');
  const [days, setDays] = useState('');
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  const [inputError, setInputError] = useState('');
  const [check, setCheck] = useState('');
  const pending = useRef(false);
  const locked = !!failure && failure.outcome !== 'rejected';
  const valueChanged = text !== originalText || json !== initialJson;
  const nameChanged = name !== (row?.title ?? '');
  const changed = valueChanged || context !== original || nameChanged;
  const guard = useUnsavedChanges(
    changed ||
      (!row && kind !== 'event') ||
      (!row && (importance !== '0.5' || trust !== '1')) ||
      !!days ||
      busy ||
      locked,
  );
  const extra = kind === 'event' ? 'time_text' : 'condition';
  const readKind = node ? 'entity' : kind;
  function attributeValue() {
    if (!json) return text;
    // JSON.parse can silently round large integers or produce Infinity.
    return JSON.parse(text, (_key, value: unknown) => {
      if (
        typeof value === 'number' &&
        (!Number.isFinite(value) || (Number.isInteger(value) && !Number.isSafeInteger(value)))
      )
        throw new Error();
      return value;
    }) as unknown;
  }
  async function submit() {
    if (pending.current || locked) return;
    setInputError('');
    let attr: unknown;
    if (!lifecycle && kind === 'attribute' && (!row || valueChanged)) {
      try {
        attr = attributeValue();
      } catch {
        setInputError('请输入有效的 JSON；大整数请使用字符串保存。');
        return;
      }
    }
    pending.current = true;
    setBusy(true);
    setFailure(undefined);
    const changes = lifecycle
      ? { status }
      : {
          ...(node
            ? {
                ...(!row || nameChanged
                  ? { [kind === 'attribute' ? 'attr_key' : 'name']: name.trim() }
                  : {}),
                ...(!row || valueChanged
                  ? kind === 'attribute'
                    ? { attr_value: attr }
                    : { entity_type: text.trim() }
                  : {}),
              }
            : {
                ...(!row || valueChanged ? { content: text } : {}),
                ...(context !== original ? { [extra]: context.trim() ? context : null } : {}),
              }),
          ...(!row
            ? {
                importance: Number(importance),
                source_trust: Number(trust),
                decay_days: days ? Number(days) : null,
              }
            : {}),
        };
    try {
      const result = (await write({ kind, id: row?.id, changes })) as Result;
      if (result.outcome === 'saved' && result.id && result.status === status) {
        guard.markSaved();
        saved(result.id, status);
        return;
      }
      setFailure(result.outcome === 'saved' ? { outcome: 'unverified', id: result.id } : result);
    } catch {
      setFailure({ outcome: 'unknown', id: row?.id });
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  const key = row?.id ?? failure?.id;
  async function verify() {
    setBusy(true);
    setCheck('');
    try {
      const params = new URLSearchParams({ kind: readKind, status });
      if (key) params.set('id', key);
      else params.set('q', (node ? name.trim() : text).slice(0, 128));
      const data = (await read(params, AbortSignal.timeout(20000))) as { items: Row[] };
      const attr =
        kind === 'attribute' && !lifecycle
          ? row && !valueChanged
            ? row.attrValue
            : attributeValue()
          : undefined;
      const matches = data.items.filter(
        (item) =>
          item.kind === readKind &&
          item.status === status &&
          (!key || item.id === key) &&
          (!node || !!item.attribute === (kind === 'attribute')) &&
          (lifecycle ||
            (node
              ? item.title === (nameChanged || !row ? name.trim() : name) &&
                (kind === 'attribute'
                  ? sameValue(item.attrValue, attr)
                  : item.text === (valueChanged || !row ? text.trim() : text))
              : item.text === text &&
                ((kind === 'event' ? item.timeText : item.context) ?? '') ===
                  (context.trim() ? context : ''))),
      );
      setCheck(
        matches.length
          ? `已读到匹配记录：${matches.map((item) => item.id).join('、')}。仅核对内容与状态，不能证明图已同步。`
          : '未找到匹配记录，不能据此判断写入失败。',
      );
    } catch {
      setCheck('暂时无法核对，请保留草稿和 ID。');
    } finally {
      setBusy(false);
    }
  }
  function leave() {
    if (!busy) guard.requestLeave(close);
  }
  return (
    <Sheet drawer title={title} close={leave}>
      <form
        className="a-memory-editor"
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <div className="a-memory-scroll">
          {lifecycle ? (
            <>
              <p className="a-hint">
                {status === 'archived'
                  ? '归档后可在「已归档」中恢复，不会删除记忆。'
                  : '恢复后将重新出现在活跃列表中。'}
              </p>
              <p className="a-editor-preview">{node ? name : text}</p>
            </>
          ) : (
            <>
              <small className="a-hint">内容将用于语义索引，便于后续检索。</small>
              <label>
                记录类型
                <span className="a-select">
                  <select
                    value={kind}
                    disabled={!!row || busy || locked}
                    onChange={(e) => {
                      setKind(e.target.value as Kind);
                      setContext('');
                      setJson(false);
                      setInputError('');
                    }}
                  >
                    {Object.entries(labels).map(([value, label]) => (
                      <option key={value} value={value}>
                        {label}
                      </option>
                    ))}
                  </select>
                  <ChevronDown aria-hidden />
                </span>
              </label>
              {node && (
                <label>
                  {kind === 'entity' ? '实体名称' : '属性名称'}
                  <input
                    required
                    placeholder={
                      kind === 'entity' ? '例如：林晨、办公笔记本' : '例如：常用邮箱、偏好语言'
                    }
                    disabled={busy || locked}
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                  />
                </label>
              )}
              {kind === 'attribute' && (
                <>
                  {!row && (
                    <small className="a-hint">属性将作为独立记忆保存，不会自动关联实体。</small>
                  )}
                  <label>
                    属性值格式
                    <span className="a-select">
                      <select
                        value={json ? 'json' : 'text'}
                        disabled={busy || locked}
                        onChange={(e) => {
                          setJson(e.target.value === 'json');
                          setInputError('');
                        }}
                      >
                        <option value="text">文本</option>
                        <option value="json">JSON</option>
                      </select>
                      <ChevronDown aria-hidden />
                    </span>
                  </label>
                </>
              )}
              <label>
                {textLabel}
                <textarea
                  aria-label={textLabel}
                  required={kind !== 'attribute' || json}
                  rows={kind === 'entity' ? 2 : 4}
                  maxLength={kind === 'attribute' ? undefined : 8000}
                  placeholder={
                    kind === 'entity'
                      ? '例如：person、device、project'
                      : kind === 'attribute'
                        ? json
                          ? '例如：{"level": "high"}'
                          : '输入属性值'
                        : '输入需要记住的完整内容'
                  }
                  disabled={busy || locked}
                  value={text}
                  onChange={(e) => {
                    setText(e.target.value);
                    setInputError('');
                  }}
                />
              </label>
              {!node && (
                <label>
                  {kind === 'event' ? '时间描述' : '适用条件'}
                  <textarea
                    rows={2}
                    maxLength={2000}
                    placeholder={
                      kind === 'event'
                        ? '可选，例如：2026-04-12 下午'
                        : '可选，例如：回复工作邮件时'
                    }
                    disabled={busy || locked}
                    value={context}
                    onChange={(e) => setContext(e.target.value)}
                  />
                </label>
              )}
              {!row && (
                <>
                  <small className="a-hint">
                    手动录入 · {kind === 'event' ? '短期' : '长期'} · 评分范围 0 至 1
                  </small>
                  <div className="a-field-pair">
                    <label>
                      重要度
                      <input
                        type="number"
                        min="0"
                        max="1"
                        step="any"
                        required
                        disabled={busy || locked}
                        value={importance}
                        onChange={(e) => setImportance(e.target.value)}
                      />
                    </label>
                    <label>
                      来源可信度
                      <input
                        type="number"
                        min="0"
                        max="1"
                        step="any"
                        required
                        disabled={busy || locked}
                        value={trust}
                        onChange={(e) => setTrust(e.target.value)}
                      />
                    </label>
                  </div>
                  <label>
                    衰减天数（留空不衰减）
                    <input
                      type="number"
                      min="1"
                      max="2147483647"
                      step="1"
                      placeholder="留空则永久保留"
                      disabled={busy || locked}
                      value={days}
                      onChange={(e) => setDays(e.target.value)}
                    />
                  </label>
                </>
              )}
            </>
          )}
          {key && (
            <small className="a-hint">
              ID：<code className="a-mono-id">{key}</code>
            </small>
          )}
          {inputError && <p role="alert">{inputError}</p>}
          {failure && (
            <p role="alert">
              {failure.outcome === 'rejected' && failure.reason === 'embedding'
                ? '未写入：向量生成失败，草稿已保留。请检查向量服务，恢复后再保存。'
                : messages[failure.outcome]}
              {failure.code ? `（业务码 ${failure.code}）` : ''}
            </p>
          )}
          {check && <p role="status">{check}</p>}
        </div>
        <footer className="a-memory-actions">
          <button className="a-secondary" type="button" disabled={busy} onClick={leave}>
            取消
          </button>
          {locked ? (
            <button
              key="verify"
              type="button"
              className="a-secondary"
              disabled={busy}
              onClick={verify}
            >
              只读核对
            </button>
          ) : (
            <button
              className="a-primary"
              disabled={
                busy ||
                (!lifecycle &&
                  ((kind !== 'attribute' && !text.trim()) ||
                    (node && !name.trim()) ||
                    (!!row && !changed)))
              }
            >
              {busy ? '正在提交…' : lifecycle ? `确认${title}` : '保存记忆'}
            </button>
          )}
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
