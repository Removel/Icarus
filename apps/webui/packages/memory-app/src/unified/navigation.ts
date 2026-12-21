import { Archive, Brain, FolderOpen, Trash2 } from 'lucide-react';

export const memoryRoot = '#/memories/service';
export const graphPath = `${memoryRoot}/graph`;
export const trashPath = `${memoryRoot}/trash`;
export const topicsPath = `${memoryRoot}/topics`;
export const topicLink = (id: string) => `${memoryRoot}?${new URLSearchParams({ channel: id })}`;
export const topicListLink = (id: string) => `${topicLink(id)}&display=list`;
export const topicName = (name: string) =>
  /^personal-[a-f0-9]{32}$/.test(name) ? '个人记忆' : name;

export const memoryLinks = [
  { key: 'all', href: memoryRoot, name: '全部记忆', icon: Brain },
  { key: 'topics', href: topicsPath, name: '主题', icon: FolderOpen },
  { key: 'archived', href: `${memoryRoot}?status=archived`, name: '已归档', icon: Archive },
  { key: 'trash', href: trashPath, name: '回收站', icon: Trash2 },
];
export const memoryPaths = [memoryRoot, topicsPath, graphPath, trashPath];

export function memorySection(hash: string) {
  const [path, search] = hash.split('?');
  const params = new URLSearchParams(search);
  if (path === trashPath) return memoryLinks[3];
  if (
    path === topicsPath ||
    params.has('channel') ||
    (path === graphPath && params.get('kind') === 'channel')
  )
    return memoryLinks[1];
  return params.get('status') === 'archived' ? memoryLinks[2] : memoryLinks[0];
}
