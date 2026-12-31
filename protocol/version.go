// Copyright 2026 Google LLC
// SPDX-License-Identifier: Apache-2.0

package protocol

// WIRE_PROTOCOL_VERSION 是 CLI 在 system/init 公告的协议版本，独立于 SDK 版本。
// 补丁版本只更新文档，次版本可增加可选字段或消息类型，主版本变化需要拒绝握手。
const WIRE_PROTOCOL_VERSION = "1.5.0"

type WireProtocolVersion = string
