# Calling askx from a CodeMode script

CodeMode (ToolNexus harness, `coretools: codemode`) lets a model write a short JavaScript program that calls the toolkit as
`ops.<tool>(args)` and `print()`s the result. CodeMode is a ToolNexus harness, not an askx API: a script reaches askx the way
it reaches any program, through the `bash` operation, and askx's CLI and library share one implementation.

```sh
# the outer agent runs in CodeMode; its script shells out to a second askx call that reads the image
askx -p devin-cli-grpc --coretools codemode \
  "Write a script that uses ops.bash to run: askx -p codex-cli --attach ./shapes.png --json 'What colour is the shape? One word.' \
   then print the answer field of the JSON."
```

The equivalent script the model writes (shape, not a fixed API):

```js
const r = await ops.bash({ command: "askx -p codex-cli --attach ./shapes.png --json 'What colour is the shape? One word.'" });
print(JSON.parse(r.stdout ?? r).answer);
```

From Go, call the library directly instead (see `examples/vision`); to hand the same ability to a CodeMode script as its own operation,
register a ToolNexus custom tool whose handler calls `askx.Ask` (ToolNexus documents custom tools; askx adds nothing for it).
