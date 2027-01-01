<template>
  <el-tree
    :data="treeData"
    :props="treeProps"
    node-key="path"
    default-expand-all
    @node-click="onNodeClick"
  >
    <template #default="{ data }">
      <span class="file-node" :class="{ clickable: data.isLeaf && !data.is_binary }">
        <el-icon v-if="data.isLeaf"><Document /></el-icon>
        <el-icon v-else><Folder /></el-icon>
        <span class="file-label">{{ data.label }}</span>
        <span v-if="data.isLeaf" class="file-size">{{ formatBytes(data.size) }}</span>
        <el-tag v-if="data.isLeaf && data.is_binary" size="small" type="info">二进制</el-tag>
      </span>
    </template>
  </el-tree>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { SkillFile } from '@/api/skills'
import { formatBytes } from '@/utils/format'

interface TreeNode {
  path: string
  label: string
  size: number
  is_binary: boolean
  isLeaf: boolean
  children: TreeNode[]
}

const props = defineProps<{ files: SkillFile[] }>()

const emit = defineEmits<{
  (e: 'select', file: { path: string; size: number; is_binary: boolean }): void
}>()

const treeProps = { children: 'children', label: 'label', isLeaf: 'isLeaf' }

const treeData = computed<TreeNode[]>(() => {
  const root: TreeNode[] = []
  const findOrCreate = (list: TreeNode[], name: string, path: string): TreeNode => {
    let node = list.find((n) => n.label === name && !n.isLeaf)
    if (!node) {
      node = { path, label: name, size: 0, is_binary: false, isLeaf: false, children: [] }
      list.push(node)
    }
    return node
  }
  for (const f of props.files || []) {
    const parts = f.path.split('/').filter(Boolean)
    let list = root
    let prefix = ''
    for (let i = 0; i < parts.length; i++) {
      const part = parts[i]
      prefix = prefix ? `${prefix}/${part}` : part
      const isLast = i === parts.length - 1
      if (isLast) {
        list.push({
          path: f.path,
          label: part,
          size: f.size,
          is_binary: f.is_binary,
          isLeaf: true,
          children: []
        })
      } else {
        const dir = findOrCreate(list, part, prefix)
        list = dir.children
      }
    }
  }
  // 目录在前、文件在后，各自按名称排序
  const sortRec = (nodes: TreeNode[]) => {
    nodes.sort((a, b) => {
      if (a.isLeaf !== b.isLeaf) return a.isLeaf ? 1 : -1
      return a.label.localeCompare(b.label)
    })
    nodes.forEach((n) => sortRec(n.children))
  }
  sortRec(root)
  return root
})

function onNodeClick(data: TreeNode) {
  if (!data.isLeaf) return
  emit('select', { path: data.path, size: data.size, is_binary: data.is_binary })
}
</script>

<style scoped>
.file-node {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 13px;
  padding-right: 8px;
}
.file-node.clickable {
  cursor: pointer;
  color: var(--green);
}
.file-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.file-size {
  color: var(--sub);
  font-size: 12px;
}
</style>
