<template>
  <div class="favorites-page">
    <h2 class="page-h2">我的收藏</h2>
    <FavoritesPanel />
  </div>
</template>

<script setup lang="ts">
import FavoritesPanel from '@/components/FavoritesPanel.vue'
</script>

<style scoped>
.page-h2 {
  margin: 0 0 16px;
}
</style>
