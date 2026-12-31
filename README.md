# byte

A menu for the commands you (or someone you know) run all the time, defined in a JSON file.

## Install

    go install github.com/luciaduck/byte@latest

## Use

    byte                     # looks for commands.json
    byte path/to/menu.json   # or give it a file

Without an argument, byte looks for `commands.json` in the current folder, then next to the executable.

Start from [commands.example.json](commands.example.json).

**byte runs whatever the file says.** Read a commands file before using one you did not write.

## Configuration

| Key | Meaning |
| --- | --- |
| `title` | menu title |
| `dir` | folder where commands run, relative to the JSON file |
| `actions` | the menu entries |
| `texts` | your own wording |

Each action:

| Key | Meaning |
| --- | --- |
| `name`, `steps` | required. Each step is a list: program, then arguments |
| `description` | shown next to the name |
| `confirm` | ask before running |
| `questions` | list of `{"id", "text"}`; use the answer as `{{id}}` in steps |
| `dir` | folder for this action |
| `message` | shown on success |
| `onError` | shown on failure |
| `defer` | run when byte is closed, at most once a day; no questions allowed |

`{{time}}` is replaced with the current date and time.

Steps run in order and stop at the first failure. There is no shell, so no pipes or `&&`.

## Deferred actions

Close byte with the Exit entry: closing the window skips deferred actions, which stay pending. Pending actions are stored in your user config folder, in `byte/`, one file per commands file. Moving or renaming the commands file, or renaming an action, loses its pending state.

## Texts

byte speaks English. Override any of its messages in `texts`:

`exit`, `yes`, `no`, `confirm`, `empty`, `deferred`, `alreadySent`, `sending`, `done`, `interrupted`, `error`, `pressEnter`, `timeFormat`, `noActions`, `unknownText`, `nameAndSteps`, `deferQuestions`, `emptyStep`, `noQuestion`

The defaults are in [main.go](main.go). Keep the words in `{braces}`: byte fills them in. `timeFormat` is a [Go time layout](https://pkg.go.dev/time#pkg-constants). Errors coming from Go, libraries or the commands themselves are not translated.

## License

[BSD 3-Clause](LICENSE)
