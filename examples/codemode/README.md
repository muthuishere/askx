# Calling askx from a code-mode script

With `--tools code` the model writes a short JavaScript program that calls the toolkit as
`ops.<tool>(args)` and `print()`s the result. Code mode is a tools mode of the model's run, not an
askx API: a script reaches askx the way it reaches any program, through the `bash` operation.

```sh
# the outer run is in code mode; its script shells out to a second askx call that reads the image
askx -p devin --tools code \
  "Write a script that uses ops.bash to run: askx -p codex-cli -f ./shapes.png --json 'What colour is the shape? One word.' \
   then print the answer field of the JSON."
```

The script the model writes looks like this (the shape, not a fixed API):

```js
const r = await ops.bash({ command: "askx -p codex-cli -f ./shapes.png --json 'What colour is the shape? One word.'" });
print(JSON.parse(r.stdout ?? r).answer);
```

The second call belongs to the first one's run: it is counted in the same budget, is held to the
same approval mode, and sits one level deeper (`depth`). `askx audit` shows the two as one tree.
The profile names above (`devin`, `codex-cli`) are the ones `askx init` can write for you; use
the names of your own profiles.

From Go, call the library instead (see `examples/vision` and `examples/decide`).
