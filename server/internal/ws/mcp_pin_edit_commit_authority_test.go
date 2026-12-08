package ws

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"hypercord/server/internal/store"
)

func TestAdmittedMCPPinEditRechecksCommitAuthority(t *testing.T) {
	testAdmittedMCPMutationRechecksCommitAuthority(t, []string{"pin", "unpin", "edit"})
}

func TestAdmittedMCPDeleteRechecksCommitAuthority(t *testing.T) {
	testAdmittedMCPMutationRechecksCommitAuthority(t, []string{"delete-own", "delete-other"})
}

func TestAdmittedMCPReactionTodoRechecksCommitAuthority(t *testing.T) {
	testAdmittedMCPMutationRechecksCommitAuthority(t, []string{"reaction-add", "reaction-remove", "todo-create", "todo-clear"})
}

func TestAdmittedMCPCursorRechecksCommitAuthority(t *testing.T) {
	testAdmittedMCPMutationRechecksCommitAuthority(t, []string{"cursor-create", "cursor-advance", "cursor-stale", "cursor-future", "cursor-zero"})
}

func testAdmittedMCPMutationRechecksCommitAuthority(t *testing.T, operations []string) {
	for _, operation := range operations {
		for _, mode := range []string{"personal", "bot"} {
			if operation == "delete-other" && mode == "bot" {
				continue // Bots cannot delete another user's message; covered by the network test.
			}
			deleting := operation == "delete-own" || operation == "delete-other"
			reaction := strings.HasPrefix(operation, "reaction-")
			todo := strings.HasPrefix(operation, "todo-")
			cursor := strings.HasPrefix(operation, "cursor-")
			for _, change := range []string{"unchanged", "missing_binding", "wrong_binding", "wrong_device", "wrong_hash", "wrong_bot"} {
				if (operation == "cursor-future" || operation == "cursor-zero") && change != "unchanged" {
					continue
				}
				t.Run(operation+"/"+mode+"/"+change, func(t *testing.T) {
					st, err := store.Open(t.TempDir())
					if err != nil {
						t.Fatal(err)
					}
					defer st.Close()
					user := func(id, role string) store.User {
						return store.User{UserID: id, Username: id, Role: role, KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1, IsBot: role == "bot"}
					}
					device := func(id, userID string) store.Device {
						return store.Device{DeviceID: id, UserID: userID, CreatedAt: 1, LastSeenAt: 1}
					}
					for _, id := range []string{"actor", "peer"} {
						if err := st.CreateUserAndDevice(user(id, "admin"), device(id+"-device", id), nil); err != nil {
							t.Fatal(err)
						}
					}
					if err := st.CreateChannelWithACL(store.Channel{ChannelID: "other", Name: "other", CreatedBy: "actor", CreatedAt: 1}); err != nil {
						t.Fatal(err)
					}
					scopes := []string{"chat:read", "chat:write"}
					key := store.MCPAPIKey{KeyID: "fixture-key", KeyHash: "fixture-hash", Name: "fixture", OwnerUserID: "actor", CreatedBy: "actor", Scopes: scopes, CreatedAt: 1}
					senderID, deviceID, role := "actor", "mcp-"+key.KeyID, "admin"
					botID := ""
					if mode == "bot" {
						botID = "fixture-bot"
						senderID = "bot-user"
						deviceID = "bot-" + botID
						role = "bot"
						key.OwnerUserID = senderID
						key.BotID = botID
						bot := store.Bot{BotID: botID, UserID: senderID, OwnerUserID: "actor", Enabled: true, Scopes: scopes, CreatedAt: 1, UpdatedAt: 1}
						err = st.CreateBotAtomic(2, user(senderID, role), device(deviceID, senderID), bot, key)
					} else {
						err = st.CreateMCPAPIKey(key)
					}
					if err != nil {
						t.Fatal(err)
					}
					hub := NewHub(st, slog.Default())
					sender := &Client{UserID: senderID, DeviceID: deviceID, Role: role, MCPKeyID: key.KeyID, Scopes: normalizedGrantMap(scopes), Send: make(chan outboundFrame, 16), mcpAuthority: store.MCPMessageAuthority{KeyID: key.KeyID, KeyHash: key.KeyHash, BotID: botID}}
					sender.validateMCPLive = func() ([]string, []string, error) { return scopes, nil, nil }
					peer := &Client{UserID: "peer", DeviceID: "peer-device", Role: "admin", Send: make(chan outboundFrame, 16)}
					hub.clients[sender.DeviceID] = sender
					hub.clients[peer.DeviceID] = peer
					msg := store.Message{MessageID: "target", ChannelID: "general", SenderUserID: senderID, SenderDeviceID: deviceID, KeyEpoch: 1, Ciphertext: "original", Nonce: "original", CreatedAt: 1}
					if operation == "delete-other" {
						msg.SenderUserID, msg.SenderDeviceID = peer.UserID, peer.DeviceID
					}
					if _, _, err := st.InsertMessageForUser(msg, role); err != nil {
						t.Fatal(err)
					}
					if operation == "unpin" {
						if err := st.PinMessageForUser(msg.MessageID, senderID, role, true); err != nil {
							t.Fatal(err)
						}
					}
					// Seed unrelated state to check mutation isolation in both outcomes.
					if reaction {
						if active, err := st.ToggleReactionForUser(msg.MessageID, peer.UserID, "admin", "fixture"); err != nil || !active {
							t.Fatalf("seed peer reaction: active=%v err=%v", active, err)
						}
						if operation == "reaction-remove" {
							if active, err := st.ToggleReactionForUser(msg.MessageID, senderID, role, "fixture"); err != nil || !active {
								t.Fatalf("seed actor reaction: active=%v err=%v", active, err)
							}
						}
					}
					if todo {
						if err := st.SetTodoCheckForUser(msg.MessageID, 2, true, peer.UserID, "admin"); err != nil {
							t.Fatal(err)
						}
						if operation == "todo-clear" {
							if err := st.SetTodoCheckForUser(msg.MessageID, 1, true, senderID, role); err != nil {
								t.Fatal(err)
							}
						}
					}
					allowed := change == "unchanged" && operation != "cursor-future" && operation != "cursor-zero"
					var requestSeq, expectedSeq, peerSeq, initialSeq int64
					if cursor {
						first, err := st.GetMessageByID(msg.MessageID)
						if err != nil {
							t.Fatal(err)
						}
						second := msg
						second.MessageID += "-next"
						last, _, err := st.InsertMessageForUser(second, role)
						if err != nil || last <= first.Seq {
							t.Fatalf("seed cursor history: last=%d first=%d err=%v", last, first.Seq, err)
						}
						peerSeq = first.Seq
						if _, err := st.UpsertChannelReadForUser("general", peer.UserID, "admin", peerSeq); err != nil {
							t.Fatal(err)
						}
						requestSeq = last
						switch operation {
						case "cursor-advance":
							initialSeq = first.Seq
						case "cursor-stale":
							initialSeq, requestSeq = last, first.Seq
						case "cursor-future":
							requestSeq = last + 1
						case "cursor-zero":
							requestSeq = 0
						}
						if initialSeq != 0 {
							if _, err := st.UpsertChannelReadForUser("general", senderID, role, initialSeq); err != nil {
								t.Fatal(err)
							}
							// A stale denied write must not even refresh its timestamp.
							if _, err := st.DB.Exec("UPDATE channel_reads SET updated_at=1 WHERE channel_id=? AND user_id=?", "general", senderID); err != nil {
								t.Fatal(err)
							}
						}
						expectedSeq = initialSeq
						if allowed && requestSeq > expectedSeq {
							expectedSeq = requestSeq
						}
					}
					before, err := st.GetMessageByID(msg.MessageID)
					if err != nil {
						t.Fatal(err)
					}
					typ := "msg.pin"
					payload := map[string]any{"message_id": msg.MessageID, "pinned": operation == "pin"}
					if operation == "edit" {
						typ = "msg.edit"
						payload = map[string]any{"message_id": msg.MessageID, "ciphertext": "edited", "nonce": "edited-nonce"}
					}
					if deleting {
						typ = "msg.delete"
						payload = map[string]any{"message_id": msg.MessageID}
					}
					if reaction {
						typ = "msg.react"
						payload = map[string]any{"message_id": msg.MessageID, "emoji": "fixture"}
					}
					if todo {
						typ = "msg.todo.toggle"
						payload = map[string]any{"message_id": msg.MessageID, "item_idx": 1, "done": operation == "todo-create"}
					}
					if cursor {
						typ = "msg.read"
						payload = map[string]any{"channel_id": "general", "up_to_seq": requestSeq}
					}
					b, err := json.Marshal(payload)
					if err != nil {
						t.Fatal(err)
					}
					env := Envelope{Type: typ, Payload: b}
					// Capture valid persisted authority before changing it, then invoke the
					// real dispatcher as if the socket admission had already succeeded.
					if _, _, err := st.MCPWebSocketGrants(key.KeyID, key.KeyHash, botID, senderID, deviceID, role); err != nil {
						t.Fatal(err)
					}
					switch change {
					case "unchanged":
					case "wrong_hash":
						sender.mcpAuthority.KeyHash = "different"
					case "wrong_bot":
						sender.mcpAuthority.BotID = "different"
					case "missing_binding":
						sender.mcpAuthority = store.MCPMessageAuthority{}
					case "wrong_binding":
						sender.mcpAuthority.KeyID = "other-key"
					case "wrong_device":
						// A non-assigned device cannot become the WebSocket sender. The
						// personal case even owns an active device with that ID.
						if mode == "personal" {
							deviceID = senderID + "-device"
						} else {
							deviceID = "other-device"
						}
						delete(hub.clients, sender.DeviceID)
						sender.DeviceID = deviceID
						hub.clients[sender.DeviceID] = sender
					}
					if err != nil {
						t.Fatal(err)
					}
					hub.handleMessage(sender, env)
					after, err := st.GetMessageByID(msg.MessageID)
					if err != nil {
						t.Fatal(err)
					}
					if reaction {
						wantActor := 0
						if (operation == "reaction-add" && change == "unchanged") || (operation == "reaction-remove" && change != "unchanged") {
							wantActor = 1
						}
						var actorRows, peerRows, total int
						if err := st.DB.QueryRow("SELECT COUNT(*) FROM reactions WHERE message_id=? AND user_id=? AND emoji=?", msg.MessageID, senderID, "fixture").Scan(&actorRows); err != nil {
							t.Fatal(err)
						}
						if err := st.DB.QueryRow("SELECT COUNT(*) FROM reactions WHERE message_id=? AND user_id=? AND emoji=?", msg.MessageID, peer.UserID, "fixture").Scan(&peerRows); err != nil {
							t.Fatal(err)
						}
						if err := st.DB.QueryRow("SELECT COUNT(*) FROM reactions WHERE message_id=?", msg.MessageID).Scan(&total); err != nil {
							t.Fatal(err)
						}
						if actorRows != wantActor || peerRows != 1 || total != wantActor+1 {
							t.Errorf("reaction state actor=%d peer=%d total=%d want actor=%d peer=1 total=%d", actorRows, peerRows, total, wantActor, wantActor+1)
						}
					}
					if todo {
						wantRows, wantDone := 0, 0
						if operation == "todo-clear" {
							wantRows, wantDone = 1, 1
							if change == "unchanged" {
								wantDone = 0
							}
						} else if change == "unchanged" {
							wantRows, wantDone = 1, 1
						}
						var rows, done, other, total int
						if err := st.DB.QueryRow("SELECT COUNT(*), COALESCE(SUM(done),0) FROM todo_checks WHERE message_id=? AND item_idx=1", msg.MessageID).Scan(&rows, &done); err != nil {
							t.Fatal(err)
						}
						if err := st.DB.QueryRow("SELECT COUNT(*) FROM todo_checks WHERE message_id=? AND item_idx=2 AND done=1", msg.MessageID).Scan(&other); err != nil {
							t.Fatal(err)
						}
						if err := st.DB.QueryRow("SELECT COUNT(*) FROM todo_checks WHERE message_id=?", msg.MessageID).Scan(&total); err != nil {
							t.Fatal(err)
						}
						if rows != wantRows || done != wantDone || other != 1 || total != wantRows+1 {
							t.Errorf("checklist state rows=%d done=%d other=%d total=%d want rows=%d done=%d other=1 total=%d", rows, done, other, total, wantRows, wantDone, wantRows+1)
						}
					}
					if cursor {
						reads, err := st.ListChannelReads("general")
						if err != nil {
							t.Fatal(err)
						}
						actual, exists := reads[senderID]
						wantRows := 1
						if expectedSeq != 0 {
							wantRows++
						}
						if actual != expectedSeq || exists != (expectedSeq != 0) || reads[peer.UserID] != peerSeq || len(reads) != wantRows {
							t.Errorf("cursor state actor=%d exists=%v peer=%d rows=%d want actor=%d peer=%d rows=%d", actual, exists, reads[peer.UserID], len(reads), expectedSeq, peerSeq, wantRows)
						}
						if !allowed && initialSeq != 0 {
							var updated int64
							if err := st.DB.QueryRow("SELECT updated_at FROM channel_reads WHERE channel_id=? AND user_id=?", "general", senderID).Scan(&updated); err != nil {
								t.Fatal(err)
							}
							if updated != 1 {
								t.Errorf("denied cursor timestamp changed: %d", updated)
							}
						}
					}
					if allowed {
						if deleting {
							if !after.Deleted || after.Ciphertext != "" || after.Nonce != "" {
								t.Error("allowed delete missing")
							}
						} else if operation == "edit" {
							if after.Ciphertext != "edited" || after.Nonce != "edited-nonce" || after.EditedAt == nil {
								t.Error("allowed edit missing")
							}
						} else if !reaction && !todo && !cursor && after.Pinned != (operation == "pin") {
							t.Error("allowed pin missing")
						}
						for _, c := range []*Client{sender, peer} {
							if cursor && c == sender {
								continue // Cursor events exclude the sending device.
							}
							ev := readHubTestEnvelope(t, c.Send)
							if ev.Type != typ {
								t.Errorf("event %s want %s", ev.Type, typ)
							}
							if cursor {
								var payload map[string]any
								if err := json.Unmarshal(ev.Payload, &payload); err != nil {
									t.Fatal(err)
								}
								if payload["channel_id"] != "general" || payload["user_id"] != senderID || payload["up_to_seq"] != float64(expectedSeq) {
									t.Errorf("wrong committed cursor event: %+v", payload)
								}
							}
							if reaction || todo {
								var payload map[string]any
								if err := json.Unmarshal(ev.Payload, &payload); err != nil {
									t.Fatal(err)
								}
								if payload["message_id"] != msg.MessageID || payload["user_id"] != senderID {
									t.Errorf("wrong mutation event identity: %+v", payload)
								}
								if reaction && (payload["emoji"] != "fixture" || payload["active"] != (operation == "reaction-add")) {
									t.Errorf("wrong reaction event: %+v", payload)
								}
								if todo && (payload["item_idx"] != float64(1) || payload["done"] != (operation == "todo-create")) {
									t.Errorf("wrong checklist event: %+v", payload)
								}
							}
						}
					} else {
						if after.Deleted != before.Deleted || after.Ciphertext != before.Ciphertext || after.Nonce != before.Nonce || after.Pinned != before.Pinned || after.EditedAt != nil {
							t.Error("denied mutation persisted")
						}
					}
					for _, c := range []*Client{sender, peer} {
						for len(c.Send) > 0 {
							t.Errorf("unexpected event: %s", (<-c.Send).payload)
						}
					}
				})
			}
		}
	}
}
