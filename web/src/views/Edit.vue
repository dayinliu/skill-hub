<template>
  <div class="edit-page" v-loading="loading">
    <template v-if="skill">
      <div class="edit-head">
        <h2 class="page-h2">
          编辑技能：{{ skill.display_name || skill.name }}
          <el-tag size="small" type="success">v{{ skill.latest_version }}</el-tag>
        </h2>
        <div class="head-btns">
          <el-button @click="openMetaDialog">编辑元数据</el-button>
          <el-button type="primary" @click="openSaveDialog"><el-icon><Plus /></el-icon>保存为新版本</el-button>
        </div>
      </div>

      <el-row :gutter="16" class="edit-body">
        <el-col :span="12">
          <el-input
            v-model="skillMd"
            type="textarea"
            :rows="26"
            class="md-editor mono"
            placeholder="SKILL.md 内容（Markdown）"
          />
        </el-col>
        <el-col :span="12">
          <div class="md-preview">
            <MarkdownView :content="skillMd" />
          </div>
        </el-col>
      </el-row>

      <el-dialog v-model="saveDialogVisible" title="保存为新版本" width="480px">
        <el-form label-width="90px">
          <el-form-item label="版本号" required>
            <el-input v-model="saveVersion" placeholder="X.Y.Z" />
          </el-form-item>
          <el-form-item label="变更说明">
            <el-input v-model="saveChangelog" type="textarea" :rows="3" placeholder="本次变更说明" />
          </el-form-item>
        </el-form>
        <template #footer>
          <el-button @click="saveDialogVisible = false">取消</el-button>
          <el-button type="primary" :loading="saving" @click="doSave">保存</el-button>
        </template>
      </el-dialog>

      <el-dialog v-model="metaDialogVisible" title="编辑元数据" width="520px">
        <el-form label-width="90px">
          <el-form-item label="显示名">
            <el-input v-model="meta.display_name" />
          </el-form-item>
          <el-form-item label="简介">
            <el-input v-model="meta.description" type="textarea" :rows="3" />
          </el-form-item>
          <el-form-item label="分类">
            <el-select v-model="meta.category" clearable style="width: 240px">
              <el-option v-for="c in categories" :key="c.slug" :label="c.name" :value="c.slug" />
            </el-select>
          </el-form-item>
          <el-form-item label="标签">
            <el-input v-model="meta.tagsText" placeholder="多个标签用英文逗号分隔" />
          </el-form-item>
          <el-form-item label="可见性">
            <el-radio-group v-model="meta.visibility">
              <el-radio value="public">公开</el-radio>
              <el-radio value="private">私有</el-radio>
            </el-radio-group>
          </el-form-item>
        </el-form>
        <template #footer>
          <el-button @click="metaDialogVisible = false">取消</el-button>
          <el-button type="primary" :loading="savingMeta" @click="doSaveMeta">保存</el-button>
        </template>
      </el-dialog>
    </template>

    <el-empty v-else-if="!loading" description="技能不存在或无编辑权限">
      <el-button @click="router.back()">返回</el-button>
    </el-empty>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import {
  getSkill,
  getRaw,
  getCategories,
  saveVersion,
  updateMetadata
} from '@/api/skills'
import type { Skill, CategoryItem } from '@/api/skills'
import { useAuthStore } from '@/stores/auth'
import MarkdownView from '@/components/MarkdownView.vue'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const owner = computed(() => String(route.params.owner || ''))
const name = computed(() => String(route.params.name || ''))

const loading = ref(false)
const skill = ref<Skill | null>(null)
const categories = ref<CategoryItem[]>([])
const skillMd = ref('')

const saveDialogVisible = ref(false)
const saveVersion = ref('')
const saveChangelog = ref('')
const saving = ref(false)

const metaDialogVisible = ref(false)
const savingMeta = ref(false)
const meta = reactive({
  display_name: '',
  description: '',
  category: '',
  tagsText: '',
  visibility: 'public'
})

const isAuthor = computed(() => {
  if (!auth.user || !skill.value) return false
  return auth.user.username === skill.value.owner || auth.user.role === 'admin'
})

onMounted(async () => {
  loading.value = true
  try {
    const s = await getSkill(owner.value, name.value)
    skill.value = s
    if (!isAuthor.value) {
      ElMessage.error('只有作者可以编辑该技能')
      router.replace(`/skills/${owner.value}/${name.value}`)
      return
    }
    fillMeta(s)
    try {
      skillMd.value = await getRaw(owner.value, name.value, 'SKILL.md')
    } catch {
      skillMd.value = ''
    }
    try {
      categories.value = await getCategories()
    } catch {
      // 忽略
    }
  } catch {
    skill.value = null
  } finally {
    loading.value = false
  }
})

function fillMeta(s: Skill) {
  meta.display_name = s.display_name || ''
  meta.description = s.description || ''
  meta.category = s.category_slug || ''
  meta.tagsText = (s.tags || []).join(',')
  meta.visibility = s.visibility || 'public'
}

function suggestVersion(v: string): string {
  const m = (v || '').match(/^(\d+)\.(\d+)\.(\d+)$/)
  if (!m) return '0.1.0'
  return `${m[1]}.${m[2]}.${Number(m[3]) + 1}`
}

function openSaveDialog() {
  saveVersion.value = suggestVersion(skill.value?.latest_version || '')
  saveChangelog.value = ''
  saveDialogVisible.value = true
}

async function doSave() {
  const v = saveVersion.value.trim()
  if (!/^\d+\.\d+\.\d+$/.test(v)) {
    ElMessage.warning('版本号需为 X.Y.Z 格式')
    return
  }
  saving.value = true
  try {
    await saveVersion(owner.value, name.value, {
      version: v,
      changelog: saveChangelog.value || '',
      skill_md: skillMd.value
    })
    ElMessage.success(`已保存为新版本 v${v}`)
    saveDialogVisible.value = false
    router.push(`/skills/${owner.value}/${name.value}`)
  } catch {
    // 拦截器已提示
  } finally {
    saving.value = false
  }
}

function openMetaDialog() {
  if (skill.value) fillMeta(skill.value)
  metaDialogVisible.value = true
}

async function doSaveMeta() {
  savingMeta.value = true
  try {
    await updateMetadata(owner.value, name.value, {
      display_name: meta.display_name || '',
      description: meta.description || '',
      category: meta.category || '',
      tags: meta.tagsText
        .split(/[,，]/)
        .map((t) => t.trim())
        .filter(Boolean),
      visibility: meta.visibility
    })
    ElMessage.success('元数据已更新')
    metaDialogVisible.value = false
    const s = await getSkill(owner.value, name.value)
    skill.value = s
  } catch {
    // 拦截器已提示
  } finally {
    savingMeta.value = false
  }
}
</script>

<style scoped>
.edit-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}
.page-h2 {
  margin: 0;
  font-size: 20px;
  display: flex;
  align-items: center;
  gap: 8px;
}
.md-editor :deep(textarea) {
  font-family: Consolas, Monaco, 'Courier New', monospace;
  font-size: 13px;
  line-height: 1.6;
}
.md-preview {
  border: 1px solid var(--line);
  border-radius: 6px;
  background: var(--paper);
  padding: 16px;
  height: 100%;
  max-height: 640px;
  overflow: auto;
}
</style>
