<template>
  <div class="upload-page">
    <h2 class="page-h2">上传技能</h2>

    <!-- 三段式进度（AC1：选包 → 元数据 → 预览确认）；同页分区保证返回不丢文件 -->
    <el-steps class="upload-steps" :active="stepIndex" align-center finish-status="success">
      <el-step title="选择技能包" />
      <el-step title="填写元数据" />
      <el-step title="预览确认" />
    </el-steps>

    <!-- 一、选择技能包 -->
    <el-card class="step-card">
      <template #header><b class="step-no">一</b>选择技能包</template>
      <el-upload
        v-model:file-list="fileList"
        drag
        :auto-upload="false"
        :limit="1"
        :on-change="onFileChange"
        :on-remove="onFileRemove"
        accept=".zip,.tgz,.gz,.tar.gz"
      >
        <el-icon class="el-icon--upload"><UploadFilled /></el-icon>
        <div class="el-upload__text">将技能包拖到此处，或<em>点击选择文件</em></div>
        <template #tip>
          <div class="el-upload__tip">
            支持 .zip / .tgz，包内需包含 SKILL.md；选择文件后会尝试解析 frontmatter 预填表单（宽松解析，允许失败）
          </div>
        </template>
      </el-upload>
    </el-card>

    <!-- 二、元数据 -->
    <el-card class="step-card">
      <template #header><b class="step-no">二</b>填写元数据</template>
      <el-form ref="formRef" :model="form" :rules="rules" label-width="100px" class="upload-form">
        <el-form-item label="技能包" required>
          <span v-if="packageFile" class="mono">{{ packageFile.name }}（{{ formatBytes(packageFile.size) }}）</span>
          <span v-else class="hint">尚未选择文件</span>
        </el-form-item>
        <el-form-item label="名称" prop="name">
          <el-input v-model="form.name" placeholder="小写字母数字连字符，如 my-skill" />
        </el-form-item>
        <el-form-item label="显示名">
          <el-input v-model="form.display_name" placeholder="留空则使用名称" />
        </el-form-item>
        <el-form-item label="简介">
          <el-input v-model="form.description" type="textarea" :rows="3" placeholder="技能简介" />
        </el-form-item>
        <el-form-item label="分类">
          <el-select v-model="form.category" clearable placeholder="选择分类" style="width: 240px">
            <el-option v-for="c in categories" :key="c.slug" :label="c.name" :value="c.slug" />
          </el-select>
        </el-form-item>
        <el-form-item label="标签">
          <el-input v-model="form.tags" placeholder="多个标签用英文逗号分隔，如 cli,tools" />
        </el-form-item>
        <el-form-item label="版本号" prop="version">
          <el-input v-model="form.version" placeholder="X.Y.Z，如 1.0.0" style="width: 240px" />
        </el-form-item>
        <el-form-item label="变更说明">
          <el-input v-model="form.changelog" type="textarea" :rows="2" placeholder="本次版本变更说明" />
        </el-form-item>
        <el-form-item label="可见性">
          <el-radio-group v-model="form.visibility">
            <el-radio value="public">公开</el-radio>
            <el-radio value="private">私有</el-radio>
          </el-radio-group>
        </el-form-item>
      </el-form>
    </el-card>

    <!-- 三、预览确认 -->
    <el-card class="step-card">
      <template #header><b class="step-no">三</b>预览确认</template>
      <div class="preview-grid">
        <div class="preview-item"><span class="preview-k">技能包</span><span class="mono" v-if="packageFile">{{ packageFile.name }}（{{ formatBytes(packageFile.size) }}）</span><span v-else class="hint">尚未选择文件</span></div>
        <div class="preview-item"><span class="preview-k">名称</span><span class="mono">{{ form.name || '-' }}</span></div>
        <div class="preview-item"><span class="preview-k">显示名</span><span>{{ form.display_name || form.name || '-' }}</span></div>
        <div class="preview-item"><span class="preview-k">简介</span><span>{{ form.description || '-' }}</span></div>
        <div class="preview-item"><span class="preview-k">分类</span><span>{{ categoryName || '未分类' }}</span></div>
        <div class="preview-item"><span class="preview-k">标签</span><span>{{ form.tags || '-' }}</span></div>
        <div class="preview-item"><span class="preview-k">版本号</span><span class="mono">{{ form.version || '-' }}</span></div>
        <div class="preview-item"><span class="preview-k">可见性</span>
          <el-tag size="small" :type="form.visibility === 'private' ? 'warning' : 'success'">
            {{ form.visibility === 'private' ? '私有' : '公开' }}
          </el-tag>
        </div>
        <div class="preview-item" v-if="frontmatter.name"><span class="preview-k">SKILL.md 解析</span><span class="mono">name: {{ frontmatter.name }}<template v-if="frontmatter.version"> · version: {{ frontmatter.version }}</template></span></div>
      </div>
      <el-alert
        v-if="submitError"
        type="error"
        :closable="false"
        show-icon
        title="发布失败，请检查信息或网络后重试"
        style="margin-top: 12px"
      />
      <div class="publish-row">
        <el-button type="primary" :loading="submitting" @click="submit">发布</el-button>
        <span class="hint" v-if="!packageFile">请先在第一步选择技能包</span>
      </div>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules, type UploadFile, type UploadUserFile } from 'element-plus'
import { uploadSkill, getCategories } from '@/api/skills'
import type { CategoryItem } from '@/api/skills'
import { formatBytes } from '@/utils/format'

const router = useRouter()

const fileList = ref<UploadUserFile[]>([])
const packageFile = ref<File | null>(null)
const categories = ref<CategoryItem[]>([])
const formRef = ref<FormInstance>()
const submitting = ref(false)
const submitError = ref(false)
const frontmatter = ref<Record<string, string>>({})

const form = reactive({
  name: '',
  display_name: '',
  description: '',
  category: '',
  tags: '',
  version: '',
  changelog: '',
  visibility: 'public'
})

// 三段进度：未选包=第1步；已选包且表单校验通过=第3步，否则第2步
const stepIndex = computed(() => {
  if (!packageFile.value) return 0
  const okName = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/.test(form.name) && !form.name.includes('--')
  const okVer = /^\d+\.\d+\.\d+$/.test(form.version)
  return okName && okVer ? 2 : 1
})

const categoryName = computed(() => categories.value.find((c) => c.slug === form.category)?.name || '')

function validateSkillName(_rule: unknown, value: string, callback: (err?: Error) => void) {
  const v = value || ''
  if (!/^[a-z0-9-]+$/.test(v)) return callback(new Error('只能包含小写字母、数字和连字符'))
  if (v.length < 1 || v.length > 64) return callback(new Error('长度需在 1-64 之间'))
  if (v.startsWith('-') || v.endsWith('-')) return callback(new Error('不能以连字符开头或结尾'))
  if (v.includes('--')) return callback(new Error('不能有连续连字符'))
  callback()
}

const rules: FormRules = {
  name: [
    { required: true, message: '请输入技能名称', trigger: 'blur' },
    { validator: validateSkillName, trigger: 'blur' }
  ],
  version: [
    { required: true, message: '请输入版本号', trigger: 'blur' },
    { pattern: /^\d+\.\d+\.\d+$/, message: '版本号需为 X.Y.Z 格式', trigger: 'blur' }
  ]
}

onMounted(async () => {
  try {
    categories.value = await getCategories()
  } catch {
    // 分类加载失败不阻塞
  }
})

function onFileRemove() {
  packageFile.value = null
  frontmatter.value = {}
}

function onFileChange(file: UploadFile) {
  const raw = file.raw
  if (!raw) return
  packageFile.value = raw
  frontmatter.value = {}
  extractSkillMd(raw).then((text) => {
    if (!text) return
    const fm = parseFrontmatter(text)
    frontmatter.value = fm
    // 仅在字段为空时预填，不覆盖用户输入
    if (!form.name && fm.name) form.name = fm.name.trim().toLowerCase()
    if (!form.display_name && (fm.display_name || fm.name)) form.display_name = (fm.display_name || fm.name).trim()
    if (!form.description && fm.description) form.description = fm.description.trim()
    if (!form.version && fm.version) form.version = fm.version.trim()
    if (text && !fm.name) ElMessage.info('已读取包内 SKILL.md，但未能解析出 name 字段，请手动填写')
  })
}

// ---------- 包内 SKILL.md 提取（纯前端宽松实现） ----------
// TODO(api): 前端解析仅用于预填表单，权威解析以后端为准；
// 若后端后续提供包检查接口（如 /skills/inspect），应改为调用后端获取 frontmatter。

async function extractSkillMd(file: File): Promise<string | null> {
  try {
    const bytes = new Uint8Array(await file.arrayBuffer())
    // gzip magic: 1f 8b
    if (bytes.length > 2 && bytes[0] === 0x1f && bytes[1] === 0x8b) return await readTarFromGzip(bytes)
    return await readSkillMdFromZip(bytes)
  } catch {
    return null
  }
}

async function inflate(bytes: Uint8Array, format: 'deflate-raw' | 'gzip'): Promise<Uint8Array> {
  const ds = new DecompressionStream(format)
  const stream = new Blob([bytes as BlobPart]).stream().pipeThrough(ds)
  const buf = await new Response(stream).arrayBuffer()
  return new Uint8Array(buf)
}

// 遍历 zip Local File Header，定位 SKILL.md（stored/deflate 均支持，data descriptor 条目允许失败）
async function readSkillMdFromZip(bytes: Uint8Array): Promise<string | null> {
  const decoder = new TextDecoder()
  let offset = 0
  while (offset + 30 <= bytes.length) {
    if (
      bytes[offset] !== 0x50 || bytes[offset + 1] !== 0x4b ||
      bytes[offset + 2] !== 0x03 || bytes[offset + 3] !== 0x04
    ) {
      offset += 1
      continue
    }
    const method = bytes[offset + 8] | (bytes[offset + 9] << 8)
    const compSize = readU32(bytes, offset + 18)
    const nameLen = bytes[offset + 26] | (bytes[offset + 27] << 8)
    const extraLen = bytes[offset + 28] | (bytes[offset + 29] << 8)
    const name = decoder.decode(bytes.slice(offset + 30, offset + 30 + nameLen))
    const dataStart = offset + 30 + nameLen + extraLen
    if (name === 'SKILL.md' || name.endsWith('/SKILL.md')) {
      const raw = bytes.slice(dataStart, dataStart + compSize)
      const content = method === 0 ? raw : await inflate(raw, 'deflate-raw')
      return new TextDecoder().decode(content)
    }
    if (compSize <= 0) break
    offset = dataStart + compSize
  }
  return null
}

function readU32(b: Uint8Array, o: number): number {
  return ((b[o] | (b[o + 1] << 8) | (b[o + 2] << 16) | (b[o + 3] << 24)) >>> 0)
}

// tgz：gzip 解压为 tar 流，按 512 字节块解析 tar 头定位 SKILL.md
async function readTarFromGzip(bytes: Uint8Array): Promise<string | null> {
  const tar = await inflate(bytes, 'gzip')
  const decoder = new TextDecoder()
  let offset = 0
  while (offset + 512 <= tar.length) {
    const name = decoder.decode(tar.slice(offset, offset + 100)).replace(/\0.*$/, '')
    if (!name) break
    const sizeStr = decoder.decode(tar.slice(offset + 124, offset + 136)).replace(/\0.*$/, '').trim()
    const size = parseInt(sizeStr, 8) || 0
    const contentStart = offset + 512
    if (name === 'SKILL.md' || name.endsWith('/SKILL.md')) {
      return decoder.decode(tar.slice(contentStart, contentStart + size))
    }
    offset = contentStart + Math.ceil(size / 512) * 512
  }
  return null
}

// 宽松 YAML：取 --- 之间内容，逐行匹配 key: value（不支持嵌套/多行，允许失败）
function parseFrontmatter(text: string): Record<string, string> {
  const m = text.match(/^---\s*\r?\n([\s\S]*?)\r?\n---/)
  const body = m ? m[1] : text.slice(0, 2000)
  const out: Record<string, string> = {}
  for (const line of body.split(/\r?\n/)) {
    const mm = line.match(/^([A-Za-z][\w-]*)\s*:\s*(.*)$/)
    if (mm) out[mm[1].toLowerCase()] = mm[2].trim().replace(/^["']|["']$/g, '')
  }
  return out
}

// ---------- 提交（防重复提交：loading 期间按钮禁用；失败保留现场可重试） ----------

async function submit() {
  // 入口重入守卫 + 在异步校验前即置位 submitting，消除双击竞态窗口
  if (submitting.value) return
  if (!packageFile.value) {
    ElMessage.warning('请先选择技能包文件')
    return
  }
  submitting.value = true
  submitError.value = false
  try {
    const ok = await formRef.value?.validate().catch(() => false)
    if (!ok) return
    const fd = new FormData()
    fd.append('package', packageFile.value)
    fd.append('name', form.name)
    fd.append('display_name', form.display_name || form.name)
    fd.append('description', form.description || '')
    fd.append('category', form.category || '')
    fd.append('tags', form.tags || '')
    fd.append('version', form.version)
    fd.append('changelog', form.changelog || '')
    fd.append('visibility', form.visibility)
    const res = await uploadSkill(fd)
    ElMessage.success('发布成功')
    if (res.warnings && res.warnings.length) {
      ElMessageBox.alert(res.warnings.join('\n'), '发布警告', { type: 'warning' })
    }
    router.push(`/skills/${res.skill.owner}/${res.skill.name}`)
  } catch {
    // 失败可重试：保留已填内容，停在预览确认段
    submitError.value = true
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.page-h2 {
  margin: 0 0 16px;
}
.upload-steps {
  margin-bottom: 20px;
}
.step-card {
  margin-bottom: 16px;
}
.step-no {
  display: inline-grid;
  place-items: center;
  width: 22px;
  height: 22px;
  margin-right: 8px;
  border-radius: 7px;
  background: var(--green);
  color: #fff;
  font-size: 13px;
}
html.dark .step-no {
  color: #101816;
}
.upload-form {
  margin-top: 4px;
  max-width: 640px;
}
.hint {
  color: var(--sub);
  font-size: 13px;
}
.preview-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(320px, 100%), 1fr));
  gap: 10px 24px;
}
.preview-item {
  display: flex;
  align-items: baseline;
  gap: 10px;
  font-size: 13px;
  min-width: 0;
}
.preview-k {
  flex-shrink: 0;
  width: 92px;
  color: var(--sub);
}
.publish-row {
  margin-top: 16px;
  display: flex;
  align-items: center;
  gap: 12px;
}
</style>
