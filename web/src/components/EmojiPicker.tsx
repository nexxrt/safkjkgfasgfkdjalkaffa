"use client";

import React, { useMemo, useState } from "react";
import { Search, X } from "lucide-react";
import { getRecentEmojis, pushRecentEmoji } from "@/lib/emoji-recents";

export { getRecentEmojis, pushRecentEmoji };

const EMOJI_CATEGORIES: { name: string; emojis: { ch: string; kw: string }[] }[] = [
  {
    name: "Эмоции",
    emojis: [
      { ch: "😀", kw: "smile happy улыбка" },
      { ch: "😂", kw: "laugh lol смех слезы" },
      { ch: "🤣", kw: "rofl ржач" },
      { ch: "😊", kw: "blush мило" },
      { ch: "😍", kw: "love heart_eyes любовь" },
      { ch: "🥰", kw: "love hearts" },
      { ch: "😎", kw: "cool крутой очки" },
      { ch: "🤔", kw: "think думает" },
      { ch: "🤨", kw: "sus бровь" },
      { ch: "😐", kw: "neutral покерфейс" },
      { ch: "🙄", kw: "eyeroll закатил" },
      { ch: "😮", kw: "wow шок" },
      { ch: "😱", kw: "scream страх" },
      { ch: "😢", kw: "cry слеза грусть" },
      { ch: "😭", kw: "sob плач" },
      { ch: "😡", kw: "angry злость" },
      { ch: "🤬", kw: "cursing мат" },
      { ch: "🤯", kw: "mindblown взрыв" },
      { ch: "🥳", kw: "party праздник" },
      { ch: "😴", kw: "sleep сон" },
      { ch: "🤢", kw: "sick тошнота" },
      { ch: "🤡", kw: "clown клоун" },
      { ch: "💩", kw: "poop doodoo какашка говно" },
      { ch: "👻", kw: "ghost призрак" },
      { ch: "💀", kw: "skull череп" },
      { ch: "👽", kw: "alien инопланетянин" },
      { ch: "🤖", kw: "robot робот" },
    ],
  },
  {
    name: "Жесты",
    emojis: [
      { ch: "👍", kw: "thumbsup лайк ок" },
      { ch: "👎", kw: "thumbsdown дизлайк" },
      { ch: "👌", kw: "ok окей" },
      { ch: "✌️", kw: "peace победа" },
      { ch: "🤞", kw: "fingers удача" },
      { ch: "👏", kw: "clap хлопки" },
      { ch: "🙌", kw: "hands ура" },
      { ch: "🙏", kw: "pray спасибо пожалуйста" },
      { ch: "🤝", kw: "handshake сделка" },
      { ch: "💪", kw: "muscle сила" },
      { ch: "🫡", kw: "salute честь" },
      { ch: "🤦", kw: "facepalm фейспалм" },
      { ch: "🤷", kw: "shrug пожимает" },
      { ch: "👀", kw: "eyes глаза смотрю" },
    ],
  },
  {
    name: "Символы и сердца",
    emojis: [
      { ch: "❤️", kw: "heart любовь сердце" },
      { ch: "🧡", kw: "orange heart" },
      { ch: "💛", kw: "yellow heart" },
      { ch: "💚", kw: "green heart" },
      { ch: "💙", kw: "blue heart" },
      { ch: "💜", kw: "purple heart" },
      { ch: "🖤", kw: "black heart" },
      { ch: "💔", kw: "broken heart" },
      { ch: "🔥", kw: "fire огонь топ" },
      { ch: "⭐", kw: "star звезда" },
      { ch: "✨", kw: "sparkles искры" },
      { ch: "⚡", kw: "zap молния" },
      { ch: "💥", kw: "boom бум" },
      { ch: "💯", kw: "100 сотка" },
      { ch: "✅", kw: "check готово" },
      { ch: "❌", kw: "cross нет" },
      { ch: "⚠️", kw: "warning внимание" },
      { ch: "❓", kw: "question вопрос" },
    ],
  },
  {
    name: "Еда и животные",
    emojis: [
      { ch: "🍕", kw: "pizza пицца" },
      { ch: "🍔", kw: "burger бургер" },
      { ch: "🍟", kw: "fries фри" },
      { ch: "🍺", kw: "beer пиво" },
      { ch: "☕", kw: "coffee кофе" },
      { ch: "🍿", kw: "popcorn попкорн" },
      { ch: "🎂", kw: "cake торт" },
      { ch: "🐱", kw: "cat кот" },
      { ch: "🐶", kw: "dog собака" },
      { ch: "🐸", kw: "frog лягушка" },
      { ch: "🦊", kw: "fox лиса" },
      { ch: "🦄", kw: "unicorn единорог" },
      { ch: "🐝", kw: "bee пчела" },
    ],
  },
  {
    name: "Предметы и игры",
    emojis: [
      { ch: "🎉", kw: "tada салют" },
      { ch: "🎮", kw: "game игра геймпад" },
      { ch: "🎧", kw: "headphones наушники" },
      { ch: "🎤", kw: "mic микрофон" },
      { ch: "💻", kw: "laptop код комп" },
      { ch: "🚀", kw: "rocket ракета" },
      { ch: "🏆", kw: "trophy кубок" },
      { ch: "💎", kw: "gem алмаз" },
      { ch: "🔔", kw: "bell звонок" },
      { ch: "🔒", kw: "lock замок" },
    ],
  },
];

export function EmojiPicker({
  onSelect,
  onClose,
}: {
  onSelect: (emoji: string) => void;
  onClose: () => void;
}) {
  const [search, setSearch] = useState("");
  const [recent] = useState<string[]>(() => getRecentEmojis());

  const filteredCategories = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return EMOJI_CATEGORIES;
    return EMOJI_CATEGORIES.map((cat) => ({
      name: cat.name,
      emojis: cat.emojis.filter((e) => e.ch.includes(q) || e.kw.toLowerCase().includes(q)),
    })).filter((cat) => cat.emojis.length > 0);
  }, [search]);

  return (
    <div
      data-testid="emoji-picker-popover"
      onClick={(e) => e.stopPropagation()}
      className="fixed bottom-20 right-8 z-50 w-72 rounded-xl border border-zinc-700 bg-[#2b2d31] p-2.5 shadow-2xl"
    >
      <div className="mb-2 flex items-center justify-between">
        <span className="text-[11px] font-bold uppercase text-zinc-400">Выбор эмодзи</span>
        <button onClick={onClose} className="rounded p-0.5 text-zinc-400 hover:bg-zinc-700 hover:text-white">
          <X className="h-3.5 w-3.5" />
        </button>
      </div>
      <div className="relative mb-2">
        <Search className="absolute left-2 top-1.5 h-3.5 w-3.5 text-zinc-400" />
        <input
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="Поиск эмодзи..."
          className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] py-1 pl-7 pr-2 text-xs text-white outline-none focus:border-indigo-500"
          autoFocus
        />
      </div>
      <div className="max-h-60 space-y-2.5 overflow-y-auto pr-1">
        {!search.trim() && (
          <div>
            <div className="mb-1 text-[10px] font-semibold uppercase text-zinc-400">Часто используемые</div>
            <div className="grid grid-cols-8 gap-1">
              {recent.map((em) => (
                <button
                  key={`rec-${em}`}
                  data-testid={`picker-emoji-${em}`}
                  onClick={() => onSelect(em)}
                  className="flex h-7 w-7 items-center justify-center rounded text-base hover:bg-zinc-700"
                >
                  {em}
                </button>
              ))}
            </div>
          </div>
        )}
        {filteredCategories.map((cat) => (
          <div key={cat.name}>
            <div className="mb-1 text-[10px] font-semibold uppercase text-zinc-400">{cat.name}</div>
            <div className="grid grid-cols-8 gap-1">
              {cat.emojis.map((e) => (
                <button
                  key={`${cat.name}-${e.ch}`}
                  data-testid={`picker-emoji-${e.ch}`}
                  onClick={() => onSelect(e.ch)}
                  className="flex h-7 w-7 items-center justify-center rounded text-base hover:bg-zinc-700"
                >
                  {e.ch}
                </button>
              ))}
            </div>
          </div>
        ))}
        {filteredCategories.length === 0 && (
          <div className="py-6 text-center text-xs text-zinc-400">Ничего не найдено</div>
        )}
      </div>
    </div>
  );
}
