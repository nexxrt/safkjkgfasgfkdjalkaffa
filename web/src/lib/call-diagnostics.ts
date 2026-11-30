export interface CallConnectionInfo {
  label: string;
  hint: string;
  tone: "good" | "warning" | "error" | "neutral";
}

export function getCallConnectionInfo(iceState: string): CallConnectionInfo {
  switch (iceState) {
    case "connected":
    case "completed":
      return {
        label: "Соединение установлено",
        hint: "Это состояние ICE текущего peer connection, а не точная оценка качества медиа. В групповых звонках соединения участников могут различаться.",
        tone: "good",
      };
    case "checking":
      return {
        label: "Проверяем соединение",
        hint: "Если подключение надолго остановилось, проверьте сеть и доступность TURN.",
        tone: "warning",
      };
    case "disconnected":
      return {
        label: "Связь временно прервана",
        hint: "Идёт автоматическая попытка переподключения. Если проблема сохраняется, проверьте сеть и TURN.",
        tone: "warning",
      };
    case "failed":
      return {
        label: "Не удалось установить соединение",
        hint: "Проверьте интернет, разрешение UDP в брандмауэре и доступность TURN, затем попробуйте переподключить ICE.",
        tone: "error",
      };
    case "closed":
      return {
        label: "Соединение закрыто",
        hint: "Peer connection завершён.",
        tone: "neutral",
      };
    case "new":
      return {
        label: "Подготавливаем соединение",
        hint: "Проверьте разрешения браузера на микрофон и камеру, если вызов не продолжится.",
        tone: "neutral",
      };
    default:
      return {
        label: "Состояние соединения неизвестно",
        hint: "Браузер сообщил неизвестное состояние ICE. Проверьте подключение и доступность TURN.",
        tone: "warning",
      };
  }
}
