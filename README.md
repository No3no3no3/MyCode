# MyCode Go 启动说明

## 1. 这个项目是什么

这是一个使用 Go 编写的命令行智能体项目。

项目入口位于：

```text
./cmd/mycode
```

启动后，程序会读取模型配置，例如：

```text 
MYCODE_PROVIDER
OPENAI_MODEL
OPENAI_BASE_URL
OPENAI_API_KEY
```

配置文件优先级:
~/.claude/settings.json < ~/.mycode/mcp.json < <cwd>/.mcp.json < ~/.mycode/settings.json


然后根据配置选择对应的大模型服务，并启动 

---

## 2. 项目启动方式

项目提供了一个 Bash 启动脚本，用于自动设置模型环境变量并运行 Go 程序。
需要输入你自己的llm的provider [anthropic | openai ],model,base_url，apkey


## 3. MCP添加
```text
bash ./star_ds.sh mcp add browser --project --protocol newline-json -- npx -y @playwright/mcp@latest
```
-