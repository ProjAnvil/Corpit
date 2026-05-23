<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useRoomsStore } from '@/stores/rooms'
import RoomCard from '@/components/RoomCard.vue'
import CreateRoomDialog from '@/components/CreateRoomDialog.vue'
import { useRouter } from 'vue-router'
import { Plus, Search } from 'lucide-vue-next'

const roomsStore = useRoomsStore()
const router = useRouter()
const showCreate = ref(false)
const search = ref('')

onMounted(() => {
  roomsStore.fetchRooms()
})

function filtered() {
  if (!search.value.trim()) return roomsStore.sortedRooms
  const q = search.value.toLowerCase()
  return roomsStore.sortedRooms.filter(
    (r) =>
      r.name.toLowerCase().includes(q) ||
      (r.purpose && r.purpose.toLowerCase().includes(q)),
  )
}

function onRoomCreated(roomId: string) {
  router.push(`/rooms/${roomId}`)
}
</script>

<template>
  <div class="flex flex-col gap-4">
    <div class="flex items-center gap-3">
      <label class="input input-bordered flex items-center gap-2 flex-1 max-w-sm">
        <Search class="w-4 h-4 opacity-50" />
        <input v-model="search" type="text" class="grow" placeholder="搜索群聊..." />
      </label>
      <button class="btn btn-primary btn-sm gap-1" @click="showCreate = true">
        <Plus class="w-4 h-4" />
        创建群聊
      </button>
    </div>

    <div class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3">
      <RoomCard
        v-for="room in filtered()"
        :key="room.id"
        :room="room"
        @click="router.push(`/rooms/${room.id}`)"
      />
      <div v-if="filtered().length === 0" class="col-span-full text-center text-base-content/30 text-sm py-12">
        {{ search ? '没有找到匹配的群聊' : '暂无群聊' }}
      </div>
    </div>

    <CreateRoomDialog
      v-if="showCreate"
      @close="showCreate = false"
      @created="onRoomCreated"
    />
  </div>
</template>
