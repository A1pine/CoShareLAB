"""Minimal real-GPU validation used by the CoShareLAB admin smoke test.

Runs a tiny MNIST training/evaluation pass on the allocated Colab GPU, prints a
machine-readable result line, and relies on `colab run` to release the VM.
"""

import json
import time

import torch
from torch import nn
from torch.utils.data import DataLoader, Subset
from torchvision import datasets, transforms


def main() -> None:
    print("COSHARE_START mnist_t4_smoke", flush=True)
    if not torch.cuda.is_available():
        raise SystemExit("CUDA is not available on the allocated runtime")

    torch.manual_seed(0)
    device = torch.device("cuda")
    gpu_name = torch.cuda.get_device_name(0)

    transform = transforms.Compose(
        [transforms.ToTensor(), transforms.Normalize((0.1307,), (0.3081,))]
    )
    train_full = datasets.MNIST("/content/data", train=True, download=True, transform=transform)
    test_full = datasets.MNIST("/content/data", train=False, download=True, transform=transform)
    print(f"COSHARE_DATA ready gpu={gpu_name}", flush=True)
    train_data = Subset(train_full, range(2048))
    test_data = Subset(test_full, range(512))
    train_loader = DataLoader(train_data, batch_size=64, shuffle=True, num_workers=2)
    test_loader = DataLoader(test_data, batch_size=128)

    model = nn.Sequential(
        nn.Conv2d(1, 16, 3, padding=1),
        nn.ReLU(),
        nn.MaxPool2d(2),
        nn.Conv2d(16, 32, 3, padding=1),
        nn.ReLU(),
        nn.MaxPool2d(2),
        nn.Flatten(),
        nn.Linear(32 * 7 * 7, 64),
        nn.ReLU(),
        nn.Linear(64, 10),
    ).to(device)
    optimizer = torch.optim.Adam(model.parameters(), lr=1e-3)
    loss_fn = nn.CrossEntropyLoss()

    print("COSHARE_TRAIN begin samples=2048", flush=True)
    started = time.time()
    model.train()
    running_loss = 0.0
    seen = 0
    for images, labels in train_loader:
        images, labels = images.to(device), labels.to(device)
        optimizer.zero_grad()
        output = model(images)
        loss = loss_fn(output, labels)
        loss.backward()
        optimizer.step()
        running_loss += loss.item() * images.size(0)
        seen += images.size(0)

    print(f"COSHARE_TRAIN done loss={running_loss / max(seen, 1):.4f}", flush=True)
    print("COSHARE_EVAL begin samples=512", flush=True)
    model.eval()
    correct = 0
    total = 0
    with torch.no_grad():
        for images, labels in test_loader:
            images, labels = images.to(device), labels.to(device)
            predictions = model(images).argmax(dim=1)
            correct += (predictions == labels).sum().item()
            total += labels.size(0)

    elapsed = time.time() - started
    result = {
        "gpu": gpu_name,
        "device": str(device),
        "train_samples": seen,
        "test_samples": total,
        "epochs": 1,
        "train_loss": round(running_loss / max(seen, 1), 4),
        "test_accuracy": round(correct / max(total, 1), 4),
        "seconds": round(elapsed, 2),
        "torch": torch.__version__,
        "cuda": torch.version.cuda,
    }
    print("COSHARE_RESULT " + json.dumps(result), flush=True)


if __name__ == "__main__":
    main()
