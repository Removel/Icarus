import {
  Archive,
  BookOpen,
  Box,
  Brain,
  CalendarDays,
  Clock3,
  FolderOpen,
  Network,
  ScrollText,
  Trash2,
  UsersRound,
} from 'lucide-react';

export const memoryRoot = '#/memories/service';
export const graphPath = `${memoryRoot}/graph`;
export const trashPath = `${memoryRoot}/trash`;
export const topicsPath = `${memoryRoot}/topics`;

export const memoryGroups = [
  {
    items: [
      { key: 'all', href: memoryRoot, name: '全部记忆', icon: Brain },
      { key: 'topics', href: topicsPath, name: '主题', icon: FolderOpen },
    ],
  },
  {
    title: '内容分类',
    items: [
      { key: 'knowledge', href: `${memoryRoot}?kind=knowledge`, name: '知识', icon: BookOpen },
      { key: 'person', href: `${memoryRoot}?view=person`, name: '人际关系', icon: UsersRound },
      { key: 'event', href: `${memoryRoot}?kind=event`, name: '事件', icon: CalendarDays },
      { key: 'rule', href: `${memoryRoot}?kind=rule`, name: '规则', icon: ScrollText },
      { key: 'thing', href: `${memoryRoot}?view=thing`, name: '事物', icon: Box },
    ],
  },
  {
    title: '浏览方式',
    items: [
      { key: 'graph', href: graphPath, name: '关系图谱', icon: Network },
      { key: 'timeline', href: `${memoryRoot}?view=timeline`, name: '时间线', icon: Clock3 },
      { key: 'archived', href: `${memoryRoot}?status=archived`, name: '已归档', icon: Archive },
      { key: 'trash', href: trashPath, name: '回收站', icon: Trash2 },
    ],
  },
];

export const memoryLinks = memoryGroups.flatMap(({ items }) => items);
export const memoryPaths = [memoryRoot, topicsPath, graphPath, trashPath];

export function memorySection(hash: string) {
  const [path, search] = hash.split('?');
  const params = new URLSearchParams(search);
  const key =
    path === graphPath
      ? 'graph'
      : path === trashPath
        ? 'trash'
        : path === topicsPath
          ? 'topics'
          : (params.get('view') ??
            (params.get('status') === 'archived' ? 'archived' : params.get('kind')));
  return memoryLinks.find((item) => item.key === key) ?? memoryLinks[0];
}
