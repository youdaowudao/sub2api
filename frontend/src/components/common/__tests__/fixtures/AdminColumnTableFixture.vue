<template>
  <div class="overflow-x-auto">
    <AdminColumnTable :layout-key="layoutKey" class="min-w-full" data-test="fixture-table">
      <thead><tr>
        <th data-column-key="name" @click="sorted++">Name</th>
        <th v-for="item in columns" :key="item" :data-column-key="item">{{ item }}</th>
        <th v-if="showExtra" data-column-key="extra">Extra</th>
        <th data-column-key="select" data-column-locked>Select</th>
      </tr></thead>
      <tbody>
        <template v-for="row in rows" :key="row">
          <tr :data-row="row">
            <td>{{ row }}</td>
            <td v-for="item in columns" :key="item"><input :data-field="item" v-model="values[item]" /></td>
            <td v-if="showExtra">extra-{{ row }}</td>
            <td><button type="button" @click="clicked++">select-{{ row }}</button></td>
          </tr>
          <tr v-if="showDetail" :data-detail="row"><td :colspan="columns.length + (showExtra ? 3 : 2)">detail-{{ row }}</td></tr>
        </template>
      </tbody>
    </AdminColumnTable>
    <span data-test="sorted">{{ sorted }}</span><span data-test="clicked">{{ clicked }}</span>
  </div>
</template>
<script setup lang="ts">
import { reactive, ref } from 'vue'
import AdminColumnTable from '../../AdminColumnTable.vue'
defineProps<{ layoutKey?: string; showExtra: boolean; showDetail: boolean; rows: string[]; columns: string[] }>()
const sorted = ref(0), clicked = ref(0)
const values = reactive<Record<string, string>>({ first: 'A', second: 'B', third: 'C' })
</script>
