<script setup lang="ts">
/** 校验由页面和服务器自己做，这里只负责拦住浏览器刷新页面。 */
defineProps<{ state?: object }>()
const emit = defineEmits<{ submit: [event: SubmitEvent] }>()
</script>

<template>
  <form @submit.prevent="emit('submit', $event as SubmitEvent)"><slot /></form>
</template>
