# 主流程请求与写入核对

每行由浏览器请求、服务端结构化日志和隔离库审计按请求号关联，另比对客户端操作号、成功与失败原因。双版本依次表示管理版本和认证版本，来自成功写入后另行读取的用户行。登录和退出不改变双版本。A 为管理员，U1、U2 为同一成员在两台独立设备上的浏览器上下文。拒绝结果均为流程所需的负向对照。

## chromium

| 序号 | 上下文 | 动作 | HTTP | 审计结果或原因 | 双版本 | 服务端请求号 | 客户端操作号 |
| ---: | --- | --- | ---: | --- | --- | --- | --- |
| 1 | A | 登录 | 200 | SUCCESS | — | 0808cdb3-a164-47ad-a56c-5eb3c62dc221 | 5fe9fc2f-1aae-4b64-a39f-a6886cd31695 |
| 2 | A | 创建 | 200 | SUCCESS | 1/1 | ea317f3b-5ce5-4d3f-b922-039503a6a42d | 8bdd55e9-d3cc-4bc3-9898-8732abc0e76c |
| 3 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | 904f2b8d-20c0-4605-ac09-c88b183057fb | 87f4c8ea-f460-4d54-8e7f-2431d45b7a4a |
| 4 | U1 | 凭证设密 | 200 | SUCCESS | 2/2 | e7880e5c-79ca-46ea-a3ee-0e1d6c6ad250 | 1855392a-b1b2-4547-a811-1b0c16ef9b61 |
| 5 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | dbecfd29-8b4a-4cd5-a3b0-c4f0dca51be9 | 89a622bc-c8e2-4fbf-99e9-a8f6337e0458 |
| 6 | U1 | 登录 | 200 | SUCCESS | — | dd672f65-9e54-4005-b348-9f0fa9a60ad5 | 88cc405e-c2c8-4641-a9e7-fc0e1e03caf2 |
| 7 | A | 编辑 | 200 | SUCCESS | 3/2 | 9b0a305e-1db8-4b97-81a1-0686f1d2119e | a730a5f7-efbe-4a03-91dc-574517b181e8 |
| 8 | A | 禁用 | 200 | SUCCESS | 4/3 | 859b9b6e-ab31-4ca2-8d86-0d82dcbf8c4a | ebf953dc-111d-4277-9ada-dc0aaa62e94e |
| 9 | A | 启用 | 200 | SUCCESS | 5/3 | 5ed63ede-75b8-4b8d-90de-020bcebf6e01 | 86de5227-483c-4f63-8698-95c2346cfb00 |
| 10 | U1 | 登录 | 200 | SUCCESS | — | f79a2049-e88c-47ad-8bc8-9c276fcdb8c6 | f49f2fc5-aadc-4789-812e-5aa3ec0eeaec |
| 11 | A | 变更角色 | 200 | SUCCESS | 6/4 | 821ae8e2-1c66-45f9-b1b7-ffa4100ea13e | fbd3a3c1-2a21-4cda-9d9d-07990a5b4b7e |
| 12 | U1 | 登录 | 200 | SUCCESS | — | 927de75b-300d-4219-99ed-abd4566d4b2e | 8e7b565d-5b09-4d12-95bd-6de3ee8e9a58 |
| 13 | A | 变更角色 | 200 | SUCCESS | 7/5 | 2f6b9ddb-8ca2-4615-bc98-16ef74643fba | 7adf8bc5-fc68-4e69-8c47-9046c11a9edf |
| 14 | U1 | 登录 | 200 | SUCCESS | — | f2a324b4-bd8a-4d7f-965a-20e2313c11ab | 5931feae-66ae-4fec-a7e5-4ed3836e09f9 |
| 15 | U2 | 登录 | 200 | SUCCESS | — | 5825d488-16e6-4d63-98ac-afa040b6dec9 | ed146b4c-4f75-472c-baae-bf05ebc738c6 |
| 16 | A | 全部设备下线 | 200 | SUCCESS | 8/6 | 2ad2f04c-ecce-4ec4-9336-8a34f2ff4722 | f1d4d5e6-7375-4279-bfc1-9e62934cc016 |
| 17 | U1 | 登录 | 200 | SUCCESS | — | 16c85768-ae88-4651-911a-d9d40d2eb770 | b203c7fe-0d51-4b83-9ead-46680c096da3 |
| 18 | U2 | 登录 | 200 | SUCCESS | — | c0b9b7b7-30d4-4f8e-acaf-33bc1ebf91d7 | 6d6a5f91-213b-4e18-b9ec-19a495330476 |
| 19 | A | 重置密码 | 200 | SUCCESS | 9/7 | 6a72e31c-ae4e-4028-8d43-44bfec1ebb0e | f3ab5cc0-aa09-4e6c-97fe-c71cc6504883 |
| 20 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | e5d7ae7d-32f1-46d1-b52a-9cc1e88ef1e7 | 64a54186-1e8f-4b16-82a1-2c5ca931c1b9 |
| 21 | U1 | 凭证设密 | 200 | SUCCESS | 10/8 | 9baa8ea6-e85d-43b2-ba59-7a1ee25ac02a | 8c525918-cf42-4b6d-8b17-1858f5ec5983 |
| 22 | U1 | 登录 | 200 | SUCCESS | — | eba42a5c-615f-404d-96cc-c1013ff72521 | bef74feb-6b72-49eb-aa56-2617260c4f6e |
| 23 | U1 | 改本人密码 | 200 | SUCCESS | 11/9 | 80b68190-9325-4a01-b04f-d0c87739ca0f | caff5d6b-7186-4c8c-9c77-2fe1eefe0357 |
| 24 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | c876dfde-6bd6-4cfd-b51c-69e952fe0672 | 9b41e149-3b6e-436b-9c67-e858b8090821 |
| 25 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | 4146d1cc-83e3-4559-b473-35568de614df | cc34d2dc-3dbd-4da1-913d-3e0654b9bbae |
| 26 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | 9907f848-1c19-4dbc-994a-6f6372c37d32 | 08bd5a25-02f9-47f9-9933-391a07f61741 |
| 27 | U1 | 登录 | 200 | SUCCESS | — | b731669f-b9e2-4543-9945-ffc73b6513cd | 31c0c640-9467-4571-b7f5-ad3fd8cef9a1 |
| 28 | U1 | 退出 | 200 | SUCCESS | — | f00a92aa-141f-471b-aff0-3253f14620ba | 510da742-1e30-4a01-9cf1-f95c65dcdd40 |

## webkit

| 序号 | 上下文 | 动作 | HTTP | 审计结果或原因 | 双版本 | 服务端请求号 | 客户端操作号 |
| ---: | --- | --- | ---: | --- | --- | --- | --- |
| 1 | A | 登录 | 200 | SUCCESS | — | ff310a09-495b-4380-bec9-cbd813d18d1f | 67a4d657-4eef-4b40-9f4e-fddffadf13c7 |
| 2 | A | 创建 | 200 | SUCCESS | 1/1 | 1e13352b-17c7-47e9-a8fe-6d11a3dac0d8 | b828b3b5-dd49-4161-809d-4c83f9ed9197 |
| 3 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | 88b02312-4621-45cb-bf40-e009b7560113 | 29c1cdee-7a32-43d3-b3f4-63f578126e60 |
| 4 | U1 | 凭证设密 | 200 | SUCCESS | 2/2 | 5114434c-af21-47d3-8cd4-60629b1de851 | c6fdbd29-57c8-4335-82b6-c7f5c61f82e6 |
| 5 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | 61f1fe4e-a140-42f2-b962-b73a1268d231 | b85172aa-dc95-4118-ae2d-80bcb89d7120 |
| 6 | U1 | 登录 | 200 | SUCCESS | — | d581609c-17c7-48fd-b42c-5f71e7540ed1 | 9d9243b2-c09b-4463-90ba-4b168a5fb40e |
| 7 | A | 编辑 | 200 | SUCCESS | 3/2 | 9e6344d1-5eb6-4b3e-b3e1-0eef71e5ae1b | 4db87ccf-ba33-4acc-8d8a-885d65034a7c |
| 8 | A | 禁用 | 200 | SUCCESS | 4/3 | 3fc7fa23-c5c6-43bf-9bc5-4214248505f7 | 557a4dda-2404-4fb8-a3b4-956f37dfc221 |
| 9 | A | 启用 | 200 | SUCCESS | 5/3 | b8f9b4c0-12f8-44db-ac90-bf87304090f9 | 8c3f19db-6158-4427-a1d7-c69d87d80ae7 |
| 10 | U1 | 登录 | 200 | SUCCESS | — | 262c0c8b-5a24-42eb-86bd-1b6c1779aa72 | 52adedb0-fec8-4f44-8516-153568a76a79 |
| 11 | A | 变更角色 | 200 | SUCCESS | 6/4 | 8391c0b0-e2f1-4e62-bf39-a7b4d377d8bc | 8bb20212-d79e-4570-8471-494418f13190 |
| 12 | U1 | 登录 | 200 | SUCCESS | — | d427eec9-1098-4f1a-9f2d-d290613ca36d | 97f674dd-a8e1-40b4-95a2-d7857f0fc792 |
| 13 | A | 变更角色 | 200 | SUCCESS | 7/5 | 47e42855-1711-47b5-bf65-dd3bfb6b46e7 | 2fe48002-6d3d-4348-ac11-1220a395d02b |
| 14 | U1 | 登录 | 200 | SUCCESS | — | 2e44ce05-adeb-44ce-a271-78d556d73c96 | 0e8aae1d-95e0-4df4-a102-4a3d1eeda805 |
| 15 | U2 | 登录 | 200 | SUCCESS | — | f498b056-598a-478d-b1fc-253aefaea9b8 | 35878069-6fa8-47d7-a6ea-148955d4dd79 |
| 16 | A | 全部设备下线 | 200 | SUCCESS | 8/6 | 6550e34e-bce2-4be7-8253-ea7fb3abfd67 | 26ba9844-2b25-4c58-8a43-cec67ca363f5 |
| 17 | U1 | 登录 | 200 | SUCCESS | — | d8dd4026-debe-4cd6-8676-be871578ef3f | 85a511f3-09f4-45e9-97e3-850997fc9a4e |
| 18 | U2 | 登录 | 200 | SUCCESS | — | 53336c41-401e-4f5e-b04d-1a50a4a21cb4 | 1505f33d-9d5d-44ea-ba57-bccefeb5fc7f |
| 19 | A | 重置密码 | 200 | SUCCESS | 9/7 | acabee7c-24dc-4a7f-8c1d-e6af1b774f68 | bd419d62-cd2e-4877-8716-befc831ddb4a |
| 20 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | 455bf33d-4db7-4fad-b36d-c61d0d411a3c | 453ede92-ab67-4f62-85da-d67d6e5ae55a |
| 21 | U1 | 凭证设密 | 200 | SUCCESS | 10/8 | c0fb0b9d-79f0-4569-9eff-f7b8d546bc2a | c670ba20-fe9f-4296-952c-154180be0778 |
| 22 | U1 | 登录 | 200 | SUCCESS | — | 02f65f79-733c-4a85-8a19-b6115a60ac9b | de922864-ffb0-4dd0-b38d-86cd5b1ee44c |
| 23 | U1 | 改本人密码 | 200 | SUCCESS | 11/9 | 36b6b3ba-baaf-457c-9649-d3e4547faa0c | 66b3cc90-d5d0-4845-ab82-068aca740a89 |
| 24 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | e305f35f-f155-46c7-91e8-1422924f05a2 | 235df056-fdcb-43b4-99e5-788d39fd1c09 |
| 25 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | 69cbc0e7-bbfc-412a-ad17-795a3aaf8469 | 4cbd6b6a-7180-4116-b2e6-cf1a58fbd9e9 |
| 26 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | 03ae38f0-b315-4c7f-b5ec-258260ab2217 | 721fef8d-ceb9-4446-a2a4-59a3de342eec |
| 27 | U1 | 登录 | 200 | SUCCESS | — | 43693f7d-cf2a-4ff6-a7ef-1eae12a13179 | 142917c8-59b2-4710-be13-72fae1ac9275 |
| 28 | U1 | 退出 | 200 | SUCCESS | — | 87e3716c-a014-4042-ba3e-3729a2912efc | 0e5c4a9c-90ac-4fc7-b13f-2aabb96162e8 |
