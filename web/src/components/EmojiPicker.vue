<script setup lang="ts">
import { ref, computed } from 'vue'
import {
  Clock, Smile, Hand, Cat, Coffee,
  Car, Trophy, Lightbulb, Hash, Flag,
  Search,
} from 'lucide-vue-next'
import type { Component } from 'vue'

const emit = defineEmits<{
  select: [emoji: string]
}>()

interface Category {
  icon: Component
  label: string
  emojis: string[]
}

const categories: Category[] = [
  { icon: Clock, label: '常用', emojis: ['👍','❤️','😂','🔥','🎉','✅','👏','😍','🤔','💯','⭐','🙏','😊','👋','💪','🚀','✨','💡','🤝','👀'] },
  { icon: Smile, label: '表情', emojis: ['😀','😁','😂','🤣','😃','😄','😅','😆','😉','😊','😋','😎','🥰','😍','😘','😗','🙂','🤗','🤩','🤔','🤨','😐','😑','😶','🙄','😏','😣','😥','😮','🤐','😯','😪','😫','😴','🤤','😛','😜','😝','🤑','🤡','🥳','🥺','🥲','😇','😈','🤓','🧐'] },
  { icon: Hand, label: '手势', emojis: ['👍','👎','👏','🙌','🤝','🙏','💪','✌️','🤞','🤟','🤘','👋','✋','🖐️','👌','🤌','👆','👇','👈','👉','☝️','🫵','🫶','🤙','🖖','💅','🤳','🫱','🫲'] },
  { icon: Cat, label: '动物', emojis: ['🐶','🐱','🐭','🐹','🐰','🦊','🐻','🐼','🐨','🐯','🦁','🐮','🐷','🐸','🐵','🐔','🐧','🐦','🐤','🦄','🐝','🦋','🐌','🐞','🐙','🦀','🐠','🐳','🦈','🐊'] },
  { icon: Coffee, label: '食物', emojis: ['🍎','🍐','🍊','🍋','🍇','🍓','🫐','🍈','🍒','🍑','🥭','🍍','🥥','🥝','🍅','🥑','🍔','🍕','🍜','🍣','🍦','🍩','🍪','🎂','🍫','☕','🍵','🍺','🍷','🧋'] },
  { icon: Car, label: '出行', emojis: ['🚗','🚕','🚌','🚎','🏎️','🚑','🚒','🚐','🛻','🚚','✈️','🚀','🛸','🚁','⛵','🚢','🏠','🏢','🏗️','🌍','🌎','🌏','🗺️','🧭','🏔️','⛰️','🌋','🏖️','🏜️','🗼'] },
  { icon: Trophy, label: '活动', emojis: ['⚽','🏀','🏈','⚾','🥎','🎾','🏐','🏓','🎱','🏆','🥇','🥈','🥉','🎯','🎮','🕹️','🎲','🎭','🎨','🎤','🎧','🎬','🎪','🎫','🎗️','🏅','🎖️','🎵','🎶','🎹'] },
  { icon: Lightbulb, label: '物品', emojis: ['💼','📊','📈','📉','🗂️','📁','📂','📝','✏️','📌','📎','🔗','✅','❌','⚠️','💡','🔧','⚙️','🛠️','📅','⏰','🔔','📢','💬','💭','🤖','👨‍💻','👩‍💻','💻','📱'] },
  { icon: Hash, label: '符号', emojis: ['❤️','🧡','💛','💚','💙','💜','🤎','🖤','🤍','💔','❣️','💕','💞','💓','💗','💖','💘','💝','♥️','🔥','⭐','🌟','✨','💫','💥','💢','💦','💨','🕊️','☮️'] },
  { icon: Flag, label: '旗帜', emojis: ['🏁','🚩','🎌','🏴','🏳️','🏳️‍🌈','🇨🇳','🇺🇸','🇬🇧','🇯🇵','🇰🇷','🇫🇷','🇩🇪','🇮🇹','🇪🇸','🇧🇷','🇷🇺','🇮🇳','🇦🇺','🇨🇦'] },
]

const activeCategory = ref(0)
const searchQuery = ref('')

const displayEmojis = computed(() => {
  if (searchQuery.value.trim()) {
    // When searching, flatten all categories
    return categories.flatMap((c) => c.emojis)
  }
  // activeCategory is only ever set to a valid tab index; the empty fallback
  // merely satisfies noUncheckedIndexedAccess for an unreachable state.
  return categories[activeCategory.value]?.emojis ?? []
})

function selectEmoji(emoji: string) {
  emit('select', emoji)
}
</script>

<template>
  <div class="bg-base-100 border border-base-300 rounded-xl shadow-xl w-[320px] overflow-hidden">
    <!-- Category icon tabs -->
    <div class="flex items-center border-b border-base-300 px-1">
      <button
        v-for="(cat, i) in categories"
        :key="i"
        class="p-1.5 rounded-md transition-colors relative"
        :class="activeCategory === i
          ? 'text-primary'
          : 'text-base-content/30 hover:text-base-content/60'"
        :title="cat.label"
        @click="activeCategory = i; searchQuery = ''"
      >
        <component :is="cat.icon" class="w-4 h-4" />
        <div
          v-if="activeCategory === i"
          class="absolute bottom-0 left-1/2 -translate-x-1/2 w-4 h-0.5 bg-primary rounded-full"
        ></div>
      </button>
    </div>

    <!-- Search -->
    <div class="px-2 pt-2 pb-1">
      <label class="input input-bordered input-xs flex items-center gap-1.5 bg-base-200">
        <Search class="w-3 h-3 opacity-40" />
        <input
          v-model="searchQuery"
          type="text"
          class="grow text-xs"
          placeholder="搜索表情..."
        />
      </label>
    </div>

    <!-- Emoji grid (fixed height) -->
    <div class="h-[200px] overflow-y-auto p-2">
      <div class="grid grid-cols-8 gap-0.5">
        <button
          v-for="emoji in displayEmojis"
          :key="emoji"
          class="w-8 h-8 flex items-center justify-center rounded-md hover:bg-base-200 transition-colors text-lg cursor-pointer active:scale-90"
          @click="selectEmoji(emoji)"
        >
          {{ emoji }}
        </button>
      </div>
    </div>
  </div>
</template>
