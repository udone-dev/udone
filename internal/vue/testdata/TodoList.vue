<script setup lang="ts">
import { ref, computed, watch } from 'vue'

interface Todo {
  id: number
  text: string
  done: boolean
}

const props = withDefaults(defineProps<{ title?: string; initial?: Todo[] }>(), {
  title: 'Todos',
  initial: () => [],
})
const emit = defineEmits<{ (e: 'change', count: number): void }>()

const todos = ref<Todo[]>([...props.initial])
const draft = ref('')
const filter = ref<'all' | 'open' | 'done'>('all')
let nextId = 1

const shown = computed(() =>
  todos.value.filter((t) => filter.value === 'all' || (filter.value === 'done') === t.done),
)
const remaining = computed(() => todos.value.filter((t) => !t.done).length)

function add(): void {
  const text = draft.value.trim()
  if (!text) return
  todos.value.push({ id: nextId++, text, done: false })
  draft.value = ''
}

function remove(todo: Todo) {
  todos.value = todos.value.filter((t) => t !== todo)
}

watch(remaining, (n) => emit('change', n))
</script>

<template>
  <section class="todos">
    <h2>{{ props.title }} <small>({{ remaining }} left)</small></h2>
    <form @submit.prevent="add">
      <input v-model="draft" placeholder="What needs doing?" />
      <button :disabled="!draft.trim()">Add</button>
    </form>
    <nav>
      <button
        v-for="f in (['all', 'open', 'done'] as const)"
        :key="f"
        :class="{ active: filter === f }"
        @click="filter = f"
      >{{ f }}</button>
    </nav>
    <ul v-if="shown.length">
      <li v-for="todo in shown" :key="todo.id" :class="{ done: todo.done }">
        <label><input type="checkbox" v-model="todo.done" /> {{ todo.text }}</label>
        <button class="remove" @click="remove(todo)">×</button>
      </li>
    </ul>
    <p v-else class="empty"><slot name="empty">Nothing here.</slot></p>
  </section>
</template>

<style scoped>
.todos { max-width: 32rem; color: v-bind('props.title ? "inherit" : "gray"'); }
.done label { text-decoration: line-through; opacity: 0.6; }
nav button.active { font-weight: bold; }
.remove:hover { color: crimson; }
:deep(.hint) { font-style: italic; }
</style>
