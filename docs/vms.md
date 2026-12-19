# Virtual machines

![Virtual machines](images/vms.webp)

Virtual machines run with KVM and QEMU. Their settings are libvirt XML, so machines from other systems with libvirt can be taken over.

## Make one

1. VMs, "Add". Choose the system (Windows, Linux, others) or a template you kept.
2. Choose processors, memory and the size of its disk. The disk goes to the VM folder set under Settings, Virtual machines; an SSD pool is best.
3. Choose the disc to install from (an `.iso` file in a share).
4. "Make it and start", then "Screen" to install the system in the browser.

For Windows, add the virtio-win driver disc (Settings, Virtual machines, Drivers for Windows). **Get the newest …** shows its version and size first; **Older versions …** lists earlier ones, or takes a version number you type. It is loaded with HTTPS only and put into the folder with discs. Under "Hardware and firmware" a machine can have UEFI with Secure Boot and a TPM 2.0 chip, as Windows 11 needs.

## Everyday use

| Task | Where |
|---|---|
| Screen in the browser | "Screen". Keyboard, Ctrl + Alt + Del, paste text, full screen |
| Screen in another program | "Remote Viewer …" (a file for virt-viewer), or VNC if switched on for the machine |
| Start, shut down, hibernate | The machine's menu. "Switch off …" is like pulling the plug |
| Start with the server | "Starts itself", with an order and a delay |
| Snapshots | "Make a snapshot …". Go back to one, or remove it |
| Copy a machine | "Keep as a template …", or a full copy |
| Larger disk | "Make larger …", then extend the partition inside the system |
| Discs | "Put in a disc …", "Eject" |

## Hardware for a machine

In the machine's settings, under "Other devices of the server":

- **Graphics card:** a card used by a machine is bound to VFIO at boot (Tools, System devices). Containers can't use it at the same time. An own ROM file is possible if the card needs one.
- **USB devices** of the server.
- **Other PCI devices,** such as a network card or an NVMe drive.
- **Cores:** Settings, CPU pinning reserves cores for machines and spreads the rest.

## When the server shuts down

Settings, Virtual machines, "When the server shuts down": what happens to the machines, and how many seconds they get. Array and pools wait until all machines are off.

## Machines from another system

Machines from Unraid are taken over with their settings and disks in place (Tools, Coming from Unraid). Their TPM state and firmware variables come along, so Windows doesn't ask for its recovery key. Devices passed to a machine have to be chosen again.
