package catalog

import (
	"context"
	"google.golang.org/protobuf/proto"
	pb "stone-links/server/gen/device/v1"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func (s *Service) PreviewTypeUpdate(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewType(borrow(ctx, v, p), msg.(*pb.PreviewTypeUpdateRequest))
	return &pb.PreviewTypeUpdateResponse{Preview: out}, err
}
func (s *Service) UpdateDeviceType(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.UpdateDeviceTypeRequest)
	rec, out, err := s.commitType(borrow(ctx, v, p), r, new(pb.PreviewTypeUpdateRequest), false)
	return &pb.UpdateDeviceTypeResponse{Receipt: rec, Type: out}, err
}

func (s *Service) PreviewTypeMove(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewType(borrow(ctx, v, p), msg.(*pb.PreviewTypeMoveRequest))
	return &pb.PreviewTypeMoveResponse{Preview: out}, err
}
func (s *Service) MoveDeviceType(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.MoveDeviceTypeRequest)
	rec, out, err := s.commitType(borrow(ctx, v, p), r, new(pb.PreviewTypeMoveRequest), r.ConfirmRestore)
	return &pb.MoveDeviceTypeResponse{Receipt: rec, Type: out}, err
}

func (s *Service) PreviewTypeEnable(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewType(borrow(ctx, v, p), msg.(*pb.PreviewTypeEnableRequest))
	return &pb.PreviewTypeEnableResponse{Preview: out}, err
}
func (s *Service) EnableDeviceType(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.EnableDeviceTypeRequest)
	rec, out, err := s.commitType(borrow(ctx, v, p), r, new(pb.PreviewTypeEnableRequest), false)
	return &pb.EnableDeviceTypeResponse{Receipt: rec, Type: out}, err
}

func (s *Service) PreviewTypeDisable(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewType(borrow(ctx, v, p), msg.(*pb.PreviewTypeDisableRequest))
	return &pb.PreviewTypeDisableResponse{Preview: out}, err
}
func (s *Service) DisableDeviceType(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.DisableDeviceTypeRequest)
	rec, out, err := s.commitType(borrow(ctx, v, p), r, new(pb.PreviewTypeDisableRequest), false)
	return &pb.DisableDeviceTypeResponse{Receipt: rec, Type: out}, err
}

func (s *Service) PreviewTypeDeletion(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewType(borrow(ctx, v, p), msg.(*pb.PreviewTypeDeletionRequest))
	return &pb.PreviewTypeDeletionResponse{Preview: out}, err
}
func (s *Service) DeleteDeviceType(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.DeleteDeviceTypeRequest)
	rec, _, err := s.commitType(borrow(ctx, v, p), r, new(pb.PreviewTypeDeletionRequest), false)
	return &pb.DeleteDeviceTypeResponse{Receipt: rec}, err
}

func (s *Service) PreviewModelCreation(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewModel(borrow(ctx, v, p), msg.(*pb.PreviewModelCreationRequest))
	return &pb.PreviewModelCreationResponse{Preview: out}, err
}
func (s *Service) CreateDeviceModel(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.CreateDeviceModelRequest)
	rec, out, err := s.commitModel(borrow(ctx, v, p), r, new(pb.PreviewModelCreationRequest), r.ConfirmModelDuplicate, false)
	return &pb.CreateDeviceModelResponse{Receipt: rec, Model: out}, err
}

func (s *Service) PreviewModelUpdate(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewModel(borrow(ctx, v, p), msg.(*pb.PreviewModelUpdateRequest))
	return &pb.PreviewModelUpdateResponse{Preview: out}, err
}
func (s *Service) UpdateDeviceModel(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.UpdateDeviceModelRequest)
	rec, out, err := s.commitModel(borrow(ctx, v, p), r, new(pb.PreviewModelUpdateRequest), false, false)
	return &pb.UpdateDeviceModelResponse{Receipt: rec, Model: out}, err
}

func (s *Service) PreviewModelCorrection(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewModel(borrow(ctx, v, p), msg.(*pb.PreviewModelCorrectionRequest))
	return &pb.PreviewModelCorrectionResponse{Preview: out}, err
}
func (s *Service) CorrectModelIdentity(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.CorrectModelIdentityRequest)
	rec, out, err := s.commitModel(borrow(ctx, v, p), r, new(pb.PreviewModelCorrectionRequest), r.ConfirmModelDuplicate, r.ConfirmDeviceDuplicate)
	return &pb.CorrectModelIdentityResponse{Receipt: rec, Model: out}, err
}

func (s *Service) PreviewModelDeletion(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewModel(borrow(ctx, v, p), msg.(*pb.PreviewModelDeletionRequest))
	return &pb.PreviewModelDeletionResponse{Preview: out}, err
}
func (s *Service) DeleteDeviceModel(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.DeleteDeviceModelRequest)
	rec, _, err := s.commitModel(borrow(ctx, v, p), r, new(pb.PreviewModelDeletionRequest), false, false)
	return &pb.DeleteDeviceModelResponse{Receipt: rec}, err
}

func (s *Service) PreviewModelEnable(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewBatch(borrow(ctx, v, p), msg.(*pb.PreviewModelEnableRequest))
	return &pb.PreviewModelEnableResponse{Preview: out}, err
}
func (s *Service) EnableDeviceModels(ctx context.Context, _ in.View, _ in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.EnableDeviceModelsRequest)
	out, err := s.runBatch(ctx, r, false)
	return &pb.EnableDeviceModelsResponse{Batch: out}, err
}

func (s *Service) PreviewModelDisable(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewBatch(borrow(ctx, v, p), msg.(*pb.PreviewModelDisableRequest))
	return &pb.PreviewModelDisableResponse{Preview: out}, err
}
func (s *Service) DisableDeviceModels(ctx context.Context, _ in.View, _ in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.DisableDeviceModelsRequest)
	out, err := s.runBatch(ctx, r, false)
	return &pb.DisableDeviceModelsResponse{Batch: out}, err
}

func (s *Service) PreviewModelClassification(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	out, err := s.previewBatch(borrow(ctx, v, p), msg.(*pb.PreviewModelClassificationRequest))
	return &pb.PreviewModelClassificationResponse{Preview: out}, err
}
func (s *Service) ClassifyDeviceModels(ctx context.Context, _ in.View, _ in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.ClassifyDeviceModelsRequest)
	out, err := s.runBatch(ctx, r, r.ConfirmRestore)
	return &pb.ClassifyDeviceModelsResponse{Batch: out}, err
}
