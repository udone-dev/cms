/** Puts a button that copies the command on an install command. */
function addCopyButton(block: HTMLElement): void {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "copy";
  button.textContent = "Copy";
  const command = block.textContent.trim();
  button.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(command);
      button.textContent = "Copied";
    } catch {
      // The browser refused the clipboard: the command can still be selected.
      button.textContent = "Not copied";
    }
    setTimeout(() => (button.textContent = "Copy"), 2000);
  });
  block.after(button);
}

for (const block of document.querySelectorAll<HTMLElement>(".install pre")) addCopyButton(block);
