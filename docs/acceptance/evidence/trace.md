# 主流程请求与写入核对

每行由浏览器请求、服务端结构化日志和隔离库审计按请求号关联，另比对客户端操作号、成功与失败原因。双版本依次表示管理版本和认证版本，来自成功写入后另行读取的用户行。登录和退出不改变双版本。A 为管理员，U1、U2 为同一成员在两台独立设备上的浏览器上下文。拒绝结果均为流程所需的负向对照。

## chromium

| 序号 | 上下文 | 动作 | HTTP | 审计结果或原因 | 双版本 | 服务端请求号 | 客户端操作号 |
| ---: | --- | --- | ---: | --- | --- | --- | --- |
| 1 | A | 登录 | 200 | SUCCESS | — | 43e9fb3e-825f-415d-901e-cccd1e7e013a | 68454de4-3501-4c5f-8683-4e507296adea |
| 2 | A | 创建 | 200 | SUCCESS | 1/1 | 914d42c4-5ace-485b-90ee-ab361ada6027 | f270818e-94eb-4364-86ea-a0f718992f25 |
| 3 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | 17a09227-3f2c-4f14-a7aa-b640310b3ef3 | f9ab4b5e-22eb-4700-ad27-9879b44ca3f3 |
| 4 | U1 | 凭证设密 | 200 | SUCCESS | 2/2 | ac98b7b6-0117-41b2-8310-735ea3f3a011 | 35792d05-23bc-420d-b0fd-9609cecf1880 |
| 5 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | b001704c-a986-4190-80b0-0e69bf0699c9 | cf061971-f817-4bf8-a40a-9c8f5a2293b6 |
| 6 | U1 | 登录 | 200 | SUCCESS | — | bb8e6f7b-7b09-43fc-be9e-d9b9e88c8bf4 | 2ad2f4fb-7896-44e3-b929-7fe5106d5c5a |
| 7 | A | 编辑 | 200 | SUCCESS | 3/2 | 713c3675-8ec0-4489-bb65-d51655dba246 | e090bcc2-ab1a-4363-aff8-7251e1025076 |
| 8 | A | 禁用 | 200 | SUCCESS | 4/3 | 17d79779-becd-43fc-9b81-cbc0e2dcc740 | 52d111aa-612a-42cc-939d-f574b49f2192 |
| 9 | A | 启用 | 200 | SUCCESS | 5/3 | 6c8d1ca4-f0e3-4a19-91cd-6925475c5f8b | de0a1d8d-428a-4b31-b90a-049fa699d453 |
| 10 | U1 | 登录 | 200 | SUCCESS | — | 6ebd82ed-b29e-4c3c-83d4-c3152a33f6a5 | fff9597b-ae9b-4084-8117-3f9f0dd4d0c2 |
| 11 | A | 变更角色 | 200 | SUCCESS | 6/4 | 111df5ef-7af8-4c09-bba2-bb0ec33af7e5 | d2652f67-ed38-4a1e-a542-f7ab3c3db6ac |
| 12 | U1 | 登录 | 200 | SUCCESS | — | 19412f74-d7c6-4372-aa36-a51ec9eea8f2 | e342246b-8b4f-4c28-b024-866bd0ea1f16 |
| 13 | A | 变更角色 | 200 | SUCCESS | 7/5 | 30cf2b75-a342-495b-ba7d-63bb9e42c150 | 6e97f0d7-21df-48ea-8fb4-b6901503c018 |
| 14 | U1 | 登录 | 200 | SUCCESS | — | 4a06b9ef-d666-41ac-a490-aa8e3dae8740 | 3a944fd0-ca26-47fa-a5eb-c5aa0f6387d7 |
| 15 | U2 | 登录 | 200 | SUCCESS | — | b344ac42-0ca5-4e15-b467-13af63afa611 | 32f198fa-a09a-459d-8a30-a012d1ab1b96 |
| 16 | A | 全部设备下线 | 200 | SUCCESS | 8/6 | 9d7f007f-ce29-4aeb-923d-f9c3a61613c2 | cfbf2382-881f-4a19-a442-4f1e68b50305 |
| 17 | U1 | 登录 | 200 | SUCCESS | — | 97b518b0-381e-46c9-a0be-f2b533b16170 | 5b5c118c-aa01-465b-a95a-103a1b6f0991 |
| 18 | U2 | 登录 | 200 | SUCCESS | — | 2f90934a-cd3d-481c-92f8-06bc7ae33c08 | 065f6963-d9ea-470e-b4dc-b475532969b9 |
| 19 | A | 重置密码 | 200 | SUCCESS | 9/7 | 0bc1dd36-952b-4b21-8d1a-3e07bc74d5ab | 038500e1-316f-49e7-84fe-059b2d652a43 |
| 20 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | 9eb17bac-d5d1-43d5-b432-404fee2179dc | a24f6118-17cd-4a85-be40-e78fcaf59a4c |
| 21 | U1 | 凭证设密 | 200 | SUCCESS | 10/8 | 6352f018-9945-4ba2-a9a7-458b245d91fd | 13b14d7a-4636-42ce-b94d-7ebf2256b83c |
| 22 | U1 | 登录 | 200 | SUCCESS | — | abba892c-7701-4935-890b-cdacef74176f | e40bc046-a83b-4385-8cc7-167223eae199 |
| 23 | U1 | 改本人密码 | 200 | SUCCESS | 11/9 | e969a026-da3d-4065-9b6d-ea3117a34cca | 7d46c123-6d81-4656-b9cb-d9447c34d3a2 |
| 24 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | 683142b0-1bf7-473e-97a1-47d8f06c05b4 | e00f2b64-4ab5-4304-9ae6-efe073cb5f23 |
| 25 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | 3c1e8b6e-1d73-4c9a-ac2f-11070f2841bf | fb829982-15ff-4796-9555-4ddcce84b22d |
| 26 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | 674fef23-42dc-46b8-8ae7-1c9e6da3730f | 2c9e9834-59ef-411e-ba8e-08d6d286f559 |
| 27 | U1 | 登录 | 200 | SUCCESS | — | ebe37afa-b610-4ad1-a53c-140d58324cc9 | 894043d3-b6be-47c6-a46e-15b4b1500aba |
| 28 | U1 | 退出 | 200 | SUCCESS | — | f19a2778-23f3-4680-95e7-35584d052f3b | b700c372-2f78-45fc-81a8-3cc3358ab4da |

## webkit

| 序号 | 上下文 | 动作 | HTTP | 审计结果或原因 | 双版本 | 服务端请求号 | 客户端操作号 |
| ---: | --- | --- | ---: | --- | --- | --- | --- |
| 1 | A | 登录 | 200 | SUCCESS | — | fab89079-cf91-4817-b5c6-43620ed7835a | bd59d690-a736-411c-a87c-59867448f73d |
| 2 | A | 创建 | 200 | SUCCESS | 1/1 | 1b4951fc-a2ea-4a9e-b835-b38cb591ec2b | 32fb730f-7cc2-4d31-8d79-26605de460df |
| 3 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | 933811b8-918e-456a-80e1-00717c54c6cc | a1c78ab4-3be5-48d1-8e69-2a1691c3f0c7 |
| 4 | U1 | 凭证设密 | 200 | SUCCESS | 2/2 | 7d2e6114-1131-4019-a05a-ed74d8e5b726 | f54424c3-5dc6-42bd-8651-ae79e6512f85 |
| 5 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | fb00efc3-f4ea-4b15-a36f-d65d90930ef3 | 8e9ec1ac-e99a-498d-a13d-3c0524c2edac |
| 6 | U1 | 登录 | 200 | SUCCESS | — | eeb6877c-1609-4da7-be03-dd4034148b99 | e994563b-6aad-4357-9eac-ab618b8a658a |
| 7 | A | 编辑 | 200 | SUCCESS | 3/2 | 4d5f8637-2648-4548-a039-fea395ac3ced | 8c6b850c-7124-4690-8140-13be4c4e823d |
| 8 | A | 禁用 | 200 | SUCCESS | 4/3 | 6e4d0086-24ab-42c8-b0a0-29d84e3725f2 | 11928ab7-f739-411b-bab5-c6cf88c0897b |
| 9 | A | 启用 | 200 | SUCCESS | 5/3 | a26c26ba-fcb6-48cb-a3d8-bbd91408fba3 | b8aae298-aa92-45db-ad27-2c171f70397f |
| 10 | U1 | 登录 | 200 | SUCCESS | — | 190a8479-1771-4667-976b-880b12bce8b2 | 572a216f-38e7-4193-9f55-d2d54aa9adab |
| 11 | A | 变更角色 | 200 | SUCCESS | 6/4 | 45523be0-1453-49f2-b59a-743c85fde39e | c748e97a-5b5e-43ea-a645-73f53ea9df13 |
| 12 | U1 | 登录 | 200 | SUCCESS | — | 8d22b9eb-8c66-467e-9495-6d2467443d9d | 09ef5842-fca2-43c6-a160-e79ac0acdf5f |
| 13 | A | 变更角色 | 200 | SUCCESS | 7/5 | f3e67553-0e0e-4dfb-a1d6-98622fb4c406 | 522f3199-f6be-4854-8c9c-ab2a152ca9dc |
| 14 | U1 | 登录 | 200 | SUCCESS | — | c3df8acc-2856-4c44-9f7b-b13bb8276eb4 | 07f0ff84-6311-4fb2-b0cc-b8529b8ad2f4 |
| 15 | U2 | 登录 | 200 | SUCCESS | — | 8b3e732d-2214-466d-a966-db34b213d6b5 | f4be2034-bac3-4499-a827-a0638d3f34a5 |
| 16 | A | 全部设备下线 | 200 | SUCCESS | 8/6 | e6210f4e-ec0f-42fa-b354-dc1d83878dd3 | f5e9de44-0fea-408f-86b6-bdf5a7790d69 |
| 17 | U1 | 登录 | 200 | SUCCESS | — | 264e81d5-cab0-4b9b-8c85-9edbfc95c266 | 7e314883-1e37-409e-8a12-ab9caf880a67 |
| 18 | U2 | 登录 | 200 | SUCCESS | — | 88369a3c-1132-4b6a-a98d-977cbec5b107 | 562976b5-05d9-4ddd-845e-709670084091 |
| 19 | A | 重置密码 | 200 | SUCCESS | 9/7 | 53632c15-8f6a-4715-840d-2b5c47eb2d45 | badf0e4f-e176-4f2d-85e8-781291d86513 |
| 20 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | 6272d8f2-0c9a-4488-b235-26982cc705af | c20ab8e8-f5d7-42f7-ae5a-036fecb76fd0 |
| 21 | U1 | 凭证设密 | 200 | SUCCESS | 10/8 | 46293d08-2cf8-4bf3-97d9-0282bf21ab9c | 520ff11d-14ae-4ffa-a787-bce30d41796a |
| 22 | U1 | 登录 | 200 | SUCCESS | — | 0d3ed665-f662-44db-aff0-3442d01e47f4 | 6e908b0f-4dd1-4420-9ebd-6aee3e94f283 |
| 23 | U1 | 改本人密码 | 200 | SUCCESS | 11/9 | 810f56a8-6d53-4087-961f-1752612cb820 | a2273e96-e912-4acd-a839-b33a01776ef7 |
| 24 | U1 | 登录 | 401 | INVALID_CREDENTIALS | — | e5c7cdb1-b8a5-4776-bc60-b82c291f2e6c | 4e9e3c96-788c-461d-8994-097a3ace48c8 |
| 25 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | 5883091f-d888-41a3-8330-fa78d6451ea0 | 662143cc-f92b-4a21-b558-42dab43ca1de |
| 26 | U2 | 凭证设密 | 400 | INVALID_PASSWORD_TOKEN | — | 6d439137-d86e-494b-8aef-b2d34363560e | e92a4d1d-8ce4-4c15-b106-2ca506c2b2f7 |
| 27 | U1 | 登录 | 200 | SUCCESS | — | 2d5c772c-4574-4a59-b3dd-bb8e587302c9 | 78f8a348-a589-42b5-bfba-9c4b394d636d |
| 28 | U1 | 退出 | 200 | SUCCESS | — | ee327ca0-5282-4d6e-bd13-f38b126d05f5 | a5dc8da7-58b6-49b1-94e2-5ef3190e2363 |
